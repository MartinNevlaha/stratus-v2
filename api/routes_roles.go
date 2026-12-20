package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"time"

	"github.com/MartinNevlaha/stratus-v2/roles"
)

// maxRolesBody caps the body of PUT /api/roles; a full table is a few KB.
const maxRolesBody = 1 << 16

// rolesCatalogTTL is how long a catalog read from claude is reused; rolesCatalogFailTTL
// is how long a failed read is remembered before claude is asked again.
const (
	rolesCatalogTTL     = time.Hour
	rolesCatalogFailTTL = time.Minute
)

func (s *Server) registerRolesRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/roles", s.handleGetRoles)
	mux.HandleFunc("PUT /api/roles", s.handlePutRoles)
}

// stratusJSONPath is the project's config file, which holds the project layer.
func (s *Server) stratusJSONPath() string {
	return filepath.Join(s.projectRoot, ".stratus.json")
}

// loadRoleLayers reads the global and project layers. A layer whose file cannot be read
// or parsed is a *rolesFileError.
func (s *Server) loadRoleLayers() (global, project roles.Table, err error) {
	path := roles.GlobalPath()
	if path == "" {
		return roles.Table{}, roles.Table{}, fmt.Errorf("load roles: the home directory is unknown")
	}
	if global, err = roles.LoadGlobal(path); err != nil {
		return roles.Table{}, roles.Table{}, fmt.Errorf("load roles: %w", &rolesFileError{path: path, err: err})
	}
	if project, err = roles.LoadProject(s.stratusJSONPath()); err != nil {
		return roles.Table{}, roles.Table{}, fmt.Errorf("load roles: %w", &rolesFileError{path: s.stratusJSONPath(), err: err})
	}
	return global, project, nil
}

// rolesFileError is a roles layer whose file cannot be read or parsed. Its text names the
// file and the innermost reason only, so it can be shown to the user.
type rolesFileError struct {
	path string
	err  error
}

func (e *rolesFileError) Error() string {
	reason := e.err
	for next := errors.Unwrap(reason); next != nil; next = errors.Unwrap(reason) {
		reason = next
	}
	return fmt.Sprintf("roles file %s: %v", e.path, reason)
}

func (e *rolesFileError) Unwrap() error { return e.err }

// rolesLoadFailed answers a failed load of the roles layers: a broken roles file is
// named, any other failure is not shown.
func rolesLoadFailed(w http.ResponseWriter, err error) {
	var fe *rolesFileError
	if errors.As(err, &fe) {
		jsonErr(w, http.StatusInternalServerError, fe.Error())
		return
	}
	jsonErr(w, http.StatusInternalServerError, "load roles failed")
}

// effectiveRoles is the table the dispatch and the lead terminal run with.
func (s *Server) effectiveRoles() (roles.Table, error) {
	global, project, err := s.loadRoleLayers()
	if err != nil {
		return roles.Table{}, err
	}
	eff, _ := roles.Effective(global, project)
	return eff, nil
}

// modelCatalog is the catalog GET /api/roles shows and PUT validates against: the
// one claude reports, kept for an hour, else the static one with the error text, which
// is kept for a minute so that a broken claude is not asked on every request.
//
// The fetch does not use the request's context: a client that goes away must not leave
// "context canceled" cached as a failure.
func (s *Server) modelCatalog() (catalog []roles.Model, catalogErr string) {
	s.rolesMu.Lock()
	defer s.rolesMu.Unlock()
	if s.rolesCached != nil && time.Since(s.rolesCachedAt) < rolesCatalogTTL {
		return s.rolesCached, ""
	}
	if s.rolesFailErr != "" && time.Since(s.rolesFailedAt) < rolesCatalogFailTTL {
		return roles.StaticCatalog(), s.rolesFailErr
	}
	fetch := s.rolesCatalog
	if fetch == nil {
		fetch = func(ctx context.Context) ([]roles.Model, error) {
			claude, err := s.lookClaude()
			if err != nil {
				return nil, fmt.Errorf("find claude: %w", err)
			}
			return roles.FetchCatalog(ctx, claude)
		}
	}
	models, err := fetch(context.Background())
	if err != nil {
		log.Printf("roles: model catalog: %v", err)
		s.rolesFailErr, s.rolesFailedAt = err.Error(), time.Now()
		return roles.StaticCatalog(), s.rolesFailErr
	}
	s.rolesCached, s.rolesCachedAt, s.rolesFailErr = models, time.Now(), ""
	return models, ""
}

// rolesView answers GET /api/roles and, after a save, PUT /api/roles.
func (s *Server) rolesView(w http.ResponseWriter, r *http.Request) {
	global, project, err := s.loadRoleLayers()
	if err != nil {
		log.Printf("roles: %v", err)
		rolesLoadFailed(w, err)
		return
	}
	catalog, catalogErr := s.modelCatalog()
	eff, sources := roles.Effective(global, project)
	labels := map[string]string{}
	for _, role := range roles.AgentRoles {
		labels[string(role)] = role.Label()
	}
	json200(w, map[string]any{
		"table": eff, "global": global, "project": project, "sources": sources,
		"catalog": catalog, "catalog_error": catalogErr, "labels": labels, "default": roles.Default(),
	})
}

// handleGetRoles answers GET /api/roles. With catalog=0 it answers the effective table
// alone, without waiting for the model catalog (a cold one can take seconds), for callers
// such as the MCP server that only need the table.
func (s *Server) handleGetRoles(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Query().Get("catalog") {
	case "":
		s.rolesView(w, r)
	case "0":
		global, project, err := s.loadRoleLayers()
		if err != nil {
			log.Printf("roles: %v", err)
			rolesLoadFailed(w, err)
			return
		}
		eff, _ := roles.Effective(global, project)
		json200(w, map[string]any{"table": eff})
	default:
		jsonErr(w, http.StatusBadRequest, "catalog must be 0 or absent")
	}
}

// handlePutRoles replaces the global or the project layer with the body.
func (s *Server) handlePutRoles(w http.ResponseWriter, r *http.Request) {
	scope := r.URL.Query().Get("scope")
	if scope != "global" && scope != "project" {
		jsonErr(w, http.StatusBadRequest, "scope must be global or project")
		return
	}
	var t roles.Table
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRolesBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&t); err != nil {
		jsonErr(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	catalog, _ := s.modelCatalog()
	if err := roles.Validate(t, catalog); err != nil {
		jsonErr(w, http.StatusBadRequest, err.Error())
		return
	}
	var err error
	if scope == "global" {
		path := roles.GlobalPath()
		if path == "" {
			err = fmt.Errorf("the home directory is unknown")
		} else {
			err = roles.SaveGlobal(path, t)
		}
	} else {
		err = roles.SaveProject(s.stratusJSONPath(), t)
	}
	if err != nil {
		log.Printf("roles: save %s: %v", scope, err)
		jsonErr(w, http.StatusInternalServerError, "save roles failed")
		return
	}
	s.rolesView(w, r)
}
