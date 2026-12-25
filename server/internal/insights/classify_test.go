package insights

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/noahnghg/WiseXpense/server/internal/enrich"
)

// TestClassifyRequestAndParse checks the request Claude receives and the
// parsing of its answer, against a local stand-in for the API.
func TestClassifyRequestAndParse(t *testing.T) {
	var body map[string]any
	var beta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		json.Unmarshal(raw, &body)
		beta = r.Header.Get("anthropic-beta")
		answer, _ := json.Marshal(map[string]any{"results": []map[string]any{
			{"id": 0, "merchant": "Casa Lupe", "category": "Dining", "confidence": 0.92},
			{"id": 1, "merchant": "Mystery", "category": "Not a category", "confidence": 0.9},
			{"id": 2, "merchant": "Amazon", "category": "shopping", "confidence": 1.7},
		}})
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{
			"id": "msg_test", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
			"stop_reason": "end_turn", "usage": map[string]any{"input_tokens": 1, "output_tokens": 1},
			"content": []map[string]any{{"type": "text", "text": string(answer)}},
		})
	}))
	defer srv.Close()

	c := NewClaude("test-key", "", option.WithBaseURL(srv.URL), option.WithMaxRetries(0))
	got, err := c.Classify(context.Background(), []enrich.Item{
		{Description: "TST* CASA LUPE - SF ###", Amount: -6200, Count: 3},
		{Description: "XYZ", Amount: -100, Count: 1},
		{Description: "AMZN Mktp US*", Amount: -2300, Count: 2},
	}, []enrich.Example{{Description: "SQ *FERRY PLAZA FARMERS MKT", Merchant: "Ferry Plaza Farmers Market", Category: "Groceries"}})
	if err != nil {
		t.Fatal(err)
	}

	if len(got) != 2 || got[0].Merchant != "Casa Lupe" || got[1].Category != "Shopping" || got[1].Confidence != 1 {
		t.Errorf("parsed %+v; want Casa Lupe/Dining and Amazon/Shopping clamped to 1, unknown category dropped", got)
	}
	if body["model"] != "claude-opus-5-5" || body["fallbacks"] != "default" || !strings.Contains(beta, "server-side-fallback") {
		t.Errorf("model/fallbacks: model=%v fallbacks=%v beta=%q", body["model"], body["fallbacks"], beta)
	}
	oc, _ := body["output_config"].(map[string]any)
	if oc["effort"] != "low" || oc["format"] == nil {
		t.Errorf("output_config = %v", oc)
	}
	prompt, _ := json.Marshal(body["messages"])
	if !strings.Contains(string(prompt), "Ferry Plaza") || !strings.Contains(string(prompt), "CASA LUPE") {
		t.Errorf("prompt is missing the example or the items: %s", prompt)
	}
}
