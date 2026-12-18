package main

import (
	"context"
	"strings"
	"testing"

	"github.com/MartinNevlaha/stratus-v2/internal/insight/llm"
	"github.com/MartinNevlaha/stratus-v2/orchestration"
)

type captureLLM struct{ req llm.CompletionRequest }

func (c *captureLLM) Complete(_ context.Context, req llm.CompletionRequest) (*llm.CompletionResponse, error) {
	c.req = req
	return &llm.CompletionResponse{Content: "rich"}, nil
}
func (c *captureLLM) Provider() string { return "fake" }
func (c *captureLLM) Model() string    { return "fake" }

func TestLLMAutodocEnricher_Enrich_IncludesRunSummary(t *testing.T) {
	fake := &captureLLM{}
	e := &llmAutodocEnricher{client: fake}
	w := &orchestration.WorkflowState{ID: "flow-x", Title: "X", RunSummary: "Výsledok: zlúčené"}
	if _, err := e.Enrich(context.Background(), w, "base"); err != nil {
		t.Fatalf("Enrich: %v", err)
	}
	if got := fake.req.Messages[0].Content; !strings.Contains(got, "run_summary") || !strings.Contains(got, "zlúčené") {
		t.Errorf("context lacks the run summary:\n%s", got)
	}
}

func TestLLMAutodocEnricher_Enrich_OmitsEmptyRunSummary(t *testing.T) {
	fake := &captureLLM{}
	e := &llmAutodocEnricher{client: fake}
	if _, err := e.Enrich(context.Background(), &orchestration.WorkflowState{ID: "spec-x"}, "base"); err != nil {
		t.Fatalf("Enrich: %v", err)
	}
	if strings.Contains(fake.req.Messages[0].Content, "run_summary") {
		t.Errorf("empty run summary was sent:\n%s", fake.req.Messages[0].Content)
	}
}

func TestLLMAutodocEnricher_Enrich_CapsOutputAtMaxPageTokens(t *testing.T) {
	for _, tc := range []struct{ set, want int }{{0, 2048}, {32768, 32768}} {
		fake := &captureLLM{}
		e := &llmAutodocEnricher{client: fake, maxTokens: tc.set}
		if _, err := e.Enrich(context.Background(), &orchestration.WorkflowState{ID: "flow-x"}, "base"); err != nil {
			t.Fatalf("Enrich: %v", err)
		}
		if fake.req.MaxTokens != tc.want {
			t.Errorf("maxTokens %d: request MaxTokens = %d, want %d", tc.set, fake.req.MaxTokens, tc.want)
		}
	}
}
