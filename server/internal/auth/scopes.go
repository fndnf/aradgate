package auth

import (
	"slices"

	"github.com/aradgate/aradgate/internal/apperr"
)

const (
	ScopeGMRead      = "gm:read"
	ScopeGMWrite     = "gm:write"
	ScopeOpsPVF      = "ops:pvf"
	ScopeOpsChannel  = "ops:channel"
	ScopeOpsLauncher = "ops:launcher"
	ScopeBotManage   = "bot:manage"
	ScopeAuditManage = "audit:manage"
	ScopeTokenManage = "token:manage"
)

var allScopes = []string{
	ScopeGMRead, ScopeGMWrite, ScopeOpsPVF, ScopeOpsChannel, ScopeOpsLauncher,
	ScopeBotManage, ScopeAuditManage, ScopeTokenManage,
}

var defaultDeviceScopes = []string{ScopeGMRead, ScopeGMWrite, ScopeOpsPVF, ScopeOpsChannel}

func AllScopes() []string { return slices.Clone(allScopes) }

func normalizeScopes(scopes []string) ([]string, error) {
	for _, s := range scopes {
		if !slices.Contains(allScopes, s) {
			return nil, apperr.New(400, "INVALID_SCOPE", "unknown scope: "+s).
				With(map[string]any{"available_scopes": allScopes})
		}
	}
	out := []string{}
	for _, s := range allScopes {
		if slices.Contains(scopes, s) {
			out = append(out, s)
		}
	}
	return out, nil
}
