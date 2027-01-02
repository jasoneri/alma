package server

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"regexp"

	"github.com/yetone/alma/server-go/internal/jsonx"
	"github.com/yetone/alma/server-go/internal/providers"
)

// G442: POST /api/providers/:id/models/fetch for an ACP provider, the
// agent's session run by the Go ACP host as the provider test's is.

// acpDiscoverGo is providers' ACPDiscover hook: false while Node owns the
// ACP agents or where the provider is not one Go reads the same way.
func (s *Server) acpDiscoverGo(ctx context.Context, db *sql.DB, row *jsonx.Object) (func() ([]byte, error), bool) {
	host := s.ACP
	if host == nil {
		return nil, false
	}
	byID := func(ctx context.Context, id string) (*jsonx.Object, error) { return providers.ByID(ctx, db, id) }
	l, ok := acpLaunch(ctx, row, byID, acpPrepHost(), os.Getwd, true)
	if !ok {
		return nil, false
	}
	return func() ([]byte, error) {
		if id, _ := row.Val("id").(string); id != "" && s.Providers != nil {
			l.Progress = s.Providers.Downloaded(id)
		}
		if l.Launcher == "npx" && !npmrcRoutes(s.nodeHome()) {
			l.Proxy = providers.InstallProxyURL(ctx, db, "https://registry.npmjs.org/", s.systemProxy)
		}
		return host.DiscoverSession(ctx, l)
	}, true
}

var npmrcRouteRE = regexp.MustCompile(`(?im)^\s*(registry|proxy|https-proxy)\s*=`)

// npmrcRoutes reports whether the person told npm where to go: a mirror or a
// proxy in ~/.npmrc, which Alma's proxy would go over.
func npmrcRoutes(home string) bool {
	b, err := os.ReadFile(filepath.Join(home, ".npmrc"))
	return err == nil && npmrcRouteRE.Match(b)
}

// codexCatalogFile is codexCatalogPath() as Node's process sees it.
func (s *Server) codexCatalogFile() string {
	return providers.CodexCatalogPath(s.nodeGetenv("CODEX_HOME"), s.nodeHome())
}
