package main

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// pageRuleMirror mirrors ordinary stored rules from prompt/Admin/AI/file into
// the ordinary native context only. Refresh also reconciles captured secure
// coordinates through their own session policy; absence there is Ask, never
// an ordinary fallback. Existing once ownership is not proof of native Once.
type pageRuleMirror struct {
	mu     sync.Mutex
	latest []seam.PagePermissionRule
	rev    uint64
	wake   chan struct{}
	// applied is the rule decision Chromium last mirrored; absent means none.
	applied map[pageRuleKey]string
}

type pageRuleKey struct{ origin, permission string }

func chromiumKeepsName(k cef.ChromiumKeeps) string {
	switch k {
	case cef.ChromiumKeepsDefault:
		return "default"
	case cef.ChromiumKeepsAllow:
		return "allow"
	case cef.ChromiumKeepsOnce:
		return "once"
	case cef.ChromiumKeepsBlock:
		return "block_rule_shadow"
	}
	return "undefined"
}

// startPageRuleMirror mirrors the current rules before any saved tab loads,
// then every later revision until ctx ends.
func (b *browserWiring) startPageRuleMirror(ctx context.Context, host *cef.Host) error {
	if host == nil || b.pageAccess.current == nil || b.pageAccess.subscribe == nil {
		b.log.Warn("browser page permission chromium mirror unavailable", "effect", "stored_page_permissions_not_applied_in_chromium", "module", string(seam.ModuleBrowser),
			"receipt", true, "cause", "configuration authority is not wired to the browser")
		return fmt.Errorf("current page-permission rule authority is unavailable")
	}
	b.pageAccess.workMu.Lock()
	if ready := b.pageAccess.workReady; ready != nil {
		done := b.pageAccess.workDone
		select {
		case <-done:
		default:
			b.pageAccess.workMu.Unlock()
			select {
			case <-ready:
			case <-ctx.Done():
				return ctx.Err()
			}
			b.pageAccess.workMu.Lock()
			err := b.pageAccess.workStartError
			b.pageAccess.workMu.Unlock()
			return err
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	done, ready := make(chan struct{}), make(chan struct{})
	b.pageAccess.workStop = cancel
	b.pageAccess.workDone = done
	b.pageAccess.workReady = ready
	b.pageAccess.workStartError = nil
	b.pageAccess.workHost = host
	b.pageAccess.workMu.Unlock()
	m := &pageRuleMirror{wake: make(chan struct{}, 1)}
	b.pageAccess.wakePolicy = func() { m.offer(b.pageAccess.current()) }
	host.BindPagePermissionPolicy(b.pagePermissionPolicy, b.observePagePermissionEffectRetired, cef.PagePermissionLifecycle{
		Admit: b.admitPagePermissionOperation, IngressRefused: b.refusePagePermissionIngress, Terminal: b.observePagePermissionTerminal})
	// Subscribe first so a revision landing before the first read is not lost.
	stop := b.pageAccess.subscribe("browser-page-permission-chromium", func(s config.Snapshot) error {
		m.offer(s.Config.PagePermissions, s.Revision)
		return nil
	})
	m.offer(b.pageAccess.current())
	m.mu.Lock()
	rules, rev := m.latest, m.rev
	m.mu.Unlock()
	var startErr error
	if !m.apply(b, host, rules, rev) {
		startErr = fmt.Errorf("initial current page-permission shadows are unconfirmed; page startup is paused")
	}
	if ctx.Err() != nil {
		startErr = ctx.Err()
	}
	b.pageAccess.workMu.Lock()
	b.pageAccess.workStartError = startErr
	close(ready)
	b.pageAccess.workMu.Unlock()
	if startErr != nil {
		stop()
		cancel()
		close(done)
		return startErr
	}
	go func() {
		defer close(done)
		defer cancel()
		defer stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-m.wake:
			}
			m.mu.Lock()
			rules, rev := m.latest, m.rev
			m.mu.Unlock()
			for {
				mirrored := m.apply(b, host, rules, rev)
				recovered := b.reconcilePagePermissionOperations(host)
				if mirrored && recovered {
					break
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(time.Second):
				}
				m.mu.Lock()
				rules, rev = m.latest, m.rev
				m.mu.Unlock()
			}
		}
	}()
	return nil
}

// offer keeps the newest revision; the worker reconciles to it, so a burst of
// edits coalesces without losing the final state.
func (m *pageRuleMirror) offer(rules []seam.PagePermissionRule, rev uint64) {
	m.mu.Lock()
	if rev >= m.rev {
		m.latest, m.rev = append([]seam.PagePermissionRule(nil), rules...), rev
	}
	m.mu.Unlock()
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *pageRuleMirror) apply(b *browserWiring, host *cef.Host, rules []seam.PagePermissionRule, rev uint64) bool {
	complete := true
	want := make(map[pageRuleKey]string, len(rules))
	for _, r := range rules {
		// Malformed file rows remain loadable/removable, never normalized into
		// a grant. They cannot match the canonical request owner lookup.
		origin, usable := canonicalPageOrigin(r.Origin)
		if !usable || origin != r.Origin || config.PagePermissionNameState(r.Permission) != "active" {
			continue
		}
		d := config.PagePermissionDecision(rules, r.Origin, r.Permission)
		if d != "" && d != config.PagePermissionAllow {
			d = config.PagePermissionBlock
		} // includes the existing invalid/deny projection
		want[pageRuleKey{r.Origin, r.Permission}] = d
	}
	if m.applied == nil {
		m.applied = map[pageRuleKey]string{}
	}
	keys := make([]pageRuleKey, 0, len(want)+len(m.applied))
	for k := range want {
		keys = append(keys, k)
	}
	for k := range m.applied {
		if _, ok := want[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		return keys[i].origin < keys[j].origin || (keys[i].origin == keys[j].origin && keys[i].permission < keys[j].permission)
	})
	for _, k := range keys {
		rule := want[k]
		if rule == m.applied[k] {
			continue
		}
		got, err := host.MirrorPagePermission(k.origin, k.permission)
		args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "offered_revision", rev, "config_revision", got.Revision,
			"origin", k.origin, "permission", k.permission, "rule", ruleOrNone(got.Rule), "previous_rule", ruleOrNone(m.applied[k]),
			"chromium_setting", got.Setting}
		if err != nil {
			// applied stays as it was, so the next revision retries this pair.
			b.log.Warn("browser page permission chromium mirror failed", append(args, "error", err.Error())...)
			complete = false
			continue
		}
		b.log.Info("browser page permission chromium mirrored", args...)
		if got.Rule == "" {
			delete(m.applied, k)
		} else {
			m.applied[k] = got.Rule
		}
	}
	if err := host.RefreshPagePermissionPolicy(); err != nil {
		b.log.Warn("browser page permission chromium reconciliation pending", "module", string(seam.ModuleBrowser), "receipt", true, "error", err.Error())
		complete = false
	}
	return complete
}

func ruleOrNone(rule string) string {
	if rule == "" {
		return "none"
	}
	return rule
}
