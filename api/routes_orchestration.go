package api

import (
	"errors"
	"net/http"
	"sort"
	"time"

	"github.com/MartinNevlaha/stratus-v2/orchestration"
)

func (s *Server) handleGetWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	state, err := s.coordinator.Get(id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, err.Error())
		return
	}
	json200(w, state)
}

func (s *Server) handleAbortWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	state, err := s.coordinator.Abort(id)
	if err != nil {
		jsonErr(w, http.StatusNotFound, err.Error())
		return
	}
	s.hub.BroadcastJSON("workflow_aborted", map[string]string{"id": id})
	json200(w, state)
}

func (s *Server) handleListWorkflows(w http.ResponseWriter, r *http.Request) {
	workflows, err := s.coordinator.ListAll()
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if workflows == nil {
		workflows = []*orchestration.WorkflowState{}
	}
	json200(w, workflows)
}

func (s *Server) handleDeleteWorkflow(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.coordinator.Delete(id); err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, orchestration.ErrWorkflowNotFound) {
			status = http.StatusNotFound
		}
		jsonErr(w, status, err.Error())
		return
	}
	s.hub.BroadcastJSON("workflow_deleted", map[string]string{"id": id})
	json200(w, map[string]bool{"deleted": true})
}

type pastItem struct {
	Kind      string      `json:"kind"`
	Data      interface{} `json:"data"`
	UpdatedAt string      `json:"-"`
}

func (s *Server) handleListPast(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 20)
	offset := queryInt(r, "offset", 0)
	if limit < 1 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	if offset < 0 {
		offset = 0
	}

	wfCount, err := s.coordinator.CountPastWorkflows()
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	total := wfCount

	fetchLimit := offset + limit

	workflows, err := s.coordinator.ListPastWorkflows(0, fetchLimit)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	items := make([]pastItem, 0, len(workflows))
	for _, wf := range workflows {
		items = append(items, pastItem{Kind: "workflow", Data: wf, UpdatedAt: wf.UpdatedAt})
	}

	sort.Slice(items, func(i, j int) bool {
		ti, _ := time.Parse(time.RFC3339Nano, items[i].UpdatedAt)
		tj, _ := time.Parse(time.RFC3339Nano, items[j].UpdatedAt)
		return ti.After(tj)
	})

	if offset > len(items) {
		offset = len(items)
	}
	end := offset + limit
	if end > len(items) {
		end = len(items)
	}
	page := items[offset:end]
	if page == nil {
		page = []pastItem{}
	}

	json200(w, map[string]any{
		"items":  page,
		"total":  total,
		"offset": offset,
		"limit":  limit,
	})
}
