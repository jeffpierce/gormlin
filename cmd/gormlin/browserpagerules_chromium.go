package main

import (
	"context"
	"sort"
	"sync"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// pageRuleMirror keeps Chromium's own settings equal to the stored rules from
// any source (prompt, Admin, AI, file): allow mirrors ALLOW, all else default.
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
	}
	return "undefined"
}

// startPageRuleMirror mirrors the current rules before any saved tab loads,
// then every later revision until ctx ends.
func (b *browserWiring) startPageRuleMirror(ctx context.Context, host *cef.Host) {
	if b.pageAccess.current == nil || b.pageAccess.subscribe == nil {
		b.log.Warn("browser page permission chromium mirror unavailable", "effect", "stored_page_permissions_not_applied_in_chromium", "module", string(seam.ModuleBrowser),
			"receipt", true, "cause", "configuration authority is not wired to the browser")
		return
	}
	m := &pageRuleMirror{wake: make(chan struct{}, 1)}
	// Subscribe first so a revision landing before the first read is not lost.
	stop := b.pageAccess.subscribe("browser-page-permission-chromium", func(s config.Snapshot) error {
		m.offer(s.Config.PagePermissions, s.Revision)
		return nil
	})
	m.offer(b.pageAccess.current())
	m.mu.Lock()
	rules, rev := m.latest, m.rev
	m.mu.Unlock()
	m.apply(b, host, rules, rev)
	go func() {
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
			m.apply(b, host, rules, rev)
		}
	}()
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

func (m *pageRuleMirror) apply(b *browserWiring, host *cef.Host, rules []seam.PagePermissionRule, rev uint64) {
	want := make(map[pageRuleKey]string, len(rules))
	for _, r := range rules {
		want[pageRuleKey{r.Origin, r.Permission}] = r.Decision
	}
	if m.applied == nil {
		m.applied = map[pageRuleKey]string{}
		for k, d := range want {
			if d != config.PagePermissionAllow {
				m.applied[k] = d // already default after the sweep
			}
		}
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
		allow := rule == config.PagePermissionAllow
		got, err := host.MirrorPagePermission(k.origin, k.permission, allow)
		args := []any{"module", string(seam.ModuleBrowser), "receipt", true, "config_revision", rev,
			"origin", k.origin, "permission", k.permission, "rule", ruleOrNone(rule), "previous_rule", ruleOrNone(m.applied[k]),
			"chromium_keeps", map[bool]string{true: "allow", false: "default"}[allow], "chromium_setting", got}
		if err != nil {
			// applied stays as it was, so the next revision retries this pair.
			b.log.Warn("browser page permission chromium mirror failed", append(args, "error", err.Error())...)
			continue
		}
		b.log.Info("browser page permission chromium mirrored", args...)
		if rule == "" {
			delete(m.applied, k)
		} else {
			m.applied[k] = rule
		}
	}
}

func ruleOrNone(rule string) string {
	if rule == "" {
		return "none"
	}
	return rule
}
