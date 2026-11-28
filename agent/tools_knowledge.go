package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Autumn-27/artex/knowledge"
	actool "github.com/Autumn-27/norma/tool"
)

// Knowledge-base agent tools (RedDragon Phase 2D, ported from AntiFox under
// AGPL-3.0). SetKnowledgeStore wires the knowledge-base service; when nil the
// tools are simply not offered (they are excluded from the tool lists).

// SetKnowledgeStore wires the knowledge-base service so search_knowledge /
// list_knowledge_categories are active. nil = the tools are not offered.
func (t *ToolSet) SetKnowledgeStore(kb *knowledge.Service) { t.kb = kb }

// knowledgeTools returns the knowledge tools when the service is wired.
func (t *ToolSet) knowledgeTools() []actool.CoreTool {
	if t.kb == nil {
		return nil
	}
	return []actool.CoreTool{t.searchKnowledge(), t.listKnowledgeCategories()}
}

// search_knowledge — semantic (or keyword-fallback) retrieval over the two-layer
// knowledge base: global common knowledge + this task's own background material.
func (t *ToolSet) searchKnowledge() actool.CoreTool {
	return readTool("search_knowledge",
		"Search the knowledge base: global common knowledge (vulnerability patterns, techniques, methodology) plus this task's own material (scoring rules, authorization notes, target background, checklists). Describe in natural language what you are looking for; the most relevant passages come back. Consult it before choosing techniques or judging findings — it may carry task-specific acceptance criteria.",
		obj(map[string]any{
			"query": str("the question or topic to retrieve, in natural language"),
			"top_k": intp("how many hits to return (default 5)"),
		}, "query"),
		func(ctx context.Context, in json.RawMessage) (actool.Result, error) {
			var a struct {
				Query string `json:"query"`
				TopK  int    `json:"top_k"`
			}
			_ = json.Unmarshal(in, &a)
			if strings.TrimSpace(a.Query) == "" {
				return actool.Errorf("query must not be empty"), nil
			}
			if t.kb == nil {
				return actool.Text("knowledge base is not enabled."), nil
			}
			if a.TopK <= 0 {
				a.TopK = 5
			}
			hits, mode, err := t.kb.SearchAndLog(ctx, a.Query, t.taskID, a.TopK, t.worker)
			if err != nil {
				return actool.Errorf(fmt.Sprintf("search failed: %v", err)), nil
			}
			if len(hits) == 0 {
				return actool.Text("no relevant knowledge found."), nil
			}
			var b strings.Builder
			fmt.Fprintf(&b, "retrieval mode: %s, %d hit(s):\n", mode, len(hits))
			for i, h := range hits {
				scope := "global"
				if h.Scope == "task" {
					scope = "task-specific"
				}
				fmt.Fprintf(&b, "\n--- result %d (similarity %.0f%%, %s) ---\n[%s] %s\n%s\n",
					i+1, h.Score*100, scope, h.Category, h.Title, strings.TrimSpace(h.Content))
			}
			return actool.Text(b.String()), nil
		})
}

// list_knowledge_categories — enumerate categories so the agent can browse
// before a targeted search_knowledge call.
func (t *ToolSet) listKnowledgeCategories() actool.CoreTool {
	return readTool("list_knowledge_categories",
		"List the knowledge base's existing categories (global + this task). Browse them first, then use search_knowledge for a targeted retrieval.",
		obj(map[string]any{}),
		func(ctx context.Context, _ json.RawMessage) (actool.Result, error) {
			if t.kb == nil {
				return actool.Text("knowledge base is not enabled."), nil
			}
			cats, err := t.kb.Categories(t.taskID)
			if err != nil {
				return actool.Errorf(fmt.Sprintf("failed to list: %v", err)), nil
			}
			if len(cats) == 0 {
				return actool.Text("the knowledge base has no categories yet."), nil
			}
			return actool.Text("knowledge categories:\n- " + strings.Join(cats, "\n- ")), nil
		})
}
