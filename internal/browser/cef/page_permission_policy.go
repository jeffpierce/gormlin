//go:build windows || darwin || linux

package cef

/*
#include "shim_page_permission_store.h"
*/
import "C"

import (
	"errors"
	"unsafe"
)

// This is a view of the existing config/session owners, never a rule cache.
// ContextOnly is used only for a native-owned context shadow, not a document.
// Secure queries consult only their exact generation: missing means Ask, not
// inheritance from ordinary stored Allow/Block. Native lifetime remains separate.
type PagePermissionPolicyQuery struct {
	Profile     PagePermissionProfile
	ContextOnly bool
	RequestID   uint64
	Origin      string
	Names       []string
}
type PagePermissionRuleState struct {
	Decision string
	Pending  bool
}
type PagePermissionStamp struct{ ConfigRevision, SessionRevision uint64 }
type PagePermissionPolicy struct {
	PagePermissionStamp
	Valid bool
	Rules []PagePermissionRuleState
}
type pagePermissionPolicyReader struct {
	read func(PagePermissionPolicyQuery) PagePermissionPolicy
	// Same bounded recovery owner, not the lossy ordinary event stream.
	effectRetired func(uint64, string)
	lifecycle     PagePermissionLifecycle
}

// Memory-only ports of the same bounded request owner. Enrollment precedes
// queue acknowledgment; terminal facts do not depend on UI event delivery.
type PagePermissionLifecycle struct {
	Admit          func(PagePermissionRequest, Handle) bool
	IngressRefused func(PagePermissionProfile, uint64)
	Terminal       func(PagePermissionProfile, uint64, PagePermissionCallbackState, string)
}

var ErrPagePermissionRuleChanged = errors.New("cef: the current page-permission choice changed; request is still pending")
var ErrPagePermissionRulePending = errors.New("cef: a newer page-permission choice is still pending")

// BindPagePermissionPolicy binds memory-only policy and lifetime observations.
// Every policy invocation reads the actual owner anew; no general owner lock,
// IO/native call or wait may cross either callback boundary.
func (h *Host) BindPagePermissionPolicy(read func(PagePermissionPolicyQuery) PagePermissionPolicy, effectRetired func(uint64, string), lifecycle PagePermissionLifecycle) {
	h.pagePermissionPolicy.Store(&pagePermissionPolicyReader{read: read, effectRetired: effectRetired, lifecycle: lifecycle})
}

//export goCefPagePermissionPolicy
func goCefPagePermissionPolicy(epoch, browser, generation C.ulonglong, kind, handle C.int,
	requestID C.ulonglong, media C.int, requested C.uint, origin *C.ushort, originLen C.int,
	configRevision, sessionRevision *C.ulonglong, states *C.int) (valid C.int) {
	owner, ok := nativeHosts.Load(uint64(epoch))
	if !ok {
		return 0
	}
	reader := owner.(*Host).pagePermissionPolicy.Load()
	if reader == nil || reader.read == nil {
		return 0
	}
	q := PagePermissionPolicyQuery{Profile: permissionProfile(uint64(epoch), uint64(browser), uint64(generation), int(kind), Handle(handle)),
		ContextOnly: browser == 0, RequestID: uint64(requestID), Origin: decodeUTF16(origin, originLen), Names: PagePermissionNames(uint32(requested), media != 0)}
	p := reader.read(q)
	if !p.Valid || len(p.Rules) != len(q.Names) {
		return 0
	}
	*configRevision, *sessionRevision = C.ulonglong(p.ConfigRevision), C.ulonglong(p.SessionRevision)
	out := unsafe.Slice(states, 32)
	for bit, i := 0, 0; bit < 32; bit++ {
		out[bit] = 0
		if uint32(requested)&(1<<bit) == 0 {
			continue
		}
		r := p.Rules[i]
		i++
		if r.Pending {
			out[bit] = 3
		} else if r.Decision == "allow" {
			out[bit] = 1
		} else if r.Decision != "" {
			out[bit] = 2
		}
	}
	return 1
}
