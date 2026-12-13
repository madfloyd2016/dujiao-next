package adgateway

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

type rejectTransport struct{ t *testing.T }

func (tr rejectTransport) RoundTrip(*http.Request) (*http.Response, error) {
	tr.t.Fatal("ad gateway attempted an outbound request")
	return nil, nil
}

func TestAdGatewayStaysOffline(t *testing.T) {
	httpClient := &http.Client{Transport: rejectTransport{t}}
	for _, client := range []*Client{New(), NewClient(httpClient, "https://ads.example.invalid")} {
		data, err := client.RenderSlot(context.Background(), "dashboard", map[string]string{"tenant": "admin"})
		if err != nil || data != nil {
			t.Fatalf("expected empty slot, got %#v, %v", data, err)
		}
		if err := client.ReportImpression(context.Background(), json.RawMessage(`{}`)); err != nil {
			t.Fatalf("expected ignored impression, got %v", err)
		}
	}
}
