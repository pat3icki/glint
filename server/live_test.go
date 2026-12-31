// SPDX-License-Identifier: MIT

package server

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pat3icki/glint/pkg/blockchain"
	"github.com/pat3icki/glint/tests"
)

// registryCaller adapts Registry.Call's *Output to the server's Caller interface.
type registryCaller struct{ *blockchain.Registry }

func (c registryCaller) Call(ctx context.Context, flavour, method string, params any) ([]byte, error) {
	out, err := c.Registry.Call(ctx, flavour, method, params)
	if err != nil {
		return nil, err
	}
	return out.Data, nil
}

// Live HTTP API tests run for every flavour in tests.AllFlavours().
func TestLiveServer(t *testing.T) {
	tests.ForEachFlavour(t, func(t *testing.T, f *tests.LiveFixture) {
		h := New(Config{}, registryCaller{f.Registry}, nil).Handler()

		check := func(method, path string, body []byte, wantStatus int) *httptest.ResponseRecorder {
			t.Helper()
			req := httptest.NewRequest(method, path, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != wantStatus {
				t.Fatalf("%s %s: status = %d, want %d; body = %s", method, path, rec.Code, wantStatus, rec.Body.String())
			}
			return rec
		}

		check(http.MethodGet, "/v1/healthz", nil, http.StatusNoContent)

		rec := check(http.MethodGet, "/v1/flavours", nil, http.StatusOK)
		var flavours []struct {
			FlavourName string `json:"flavour_name"`
			Name        string `json:"name"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &flavours); err != nil {
			t.Fatalf("decode flavours: %v", err)
		}
		found := false
		for _, item := range flavours {
			if item.FlavourName == f.Plugin.FlavourName() && item.Name == f.Plugin.DisplayName() {
				found = true
			}
		}
		if !found {
			t.Errorf("flavours = %+v, want entry %q/%q", flavours, f.Plugin.FlavourName(), f.Plugin.DisplayName())
		}

		method, params, want := f.Spec.CallSample(f)
		if method == "" {
			t.Fatalf("flavour %s returned an empty call sample", f.Spec.Name)
		}
		body, err := json.Marshal(params)
		if err != nil {
			t.Fatalf("marshal call params: %v", err)
		}
		callPath := fmt.Sprintf("/v1/flavours/%s/call/%s", f.Plugin.FlavourName(), method)
		rec = check(http.MethodPost, callPath, body, http.StatusOK)
		var resp struct {
			Result string `json:"result"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("decode call response: %v", err)
		}
		if wantResult := "0x" + hex.EncodeToString(want); resp.Result != wantResult {
			t.Errorf("call result = %s, want %s", resp.Result, wantResult)
		}

		check(http.MethodPost, fmt.Sprintf("/v1/flavours/%s/call/noSuchMethod", f.Plugin.FlavourName()), nil, http.StatusNotFound)
		check(http.MethodPost, fmt.Sprintf("/v1/flavours/unknown-flavour/call/%s", method), nil, http.StatusNotFound)
		check(http.MethodPost, callPath, []byte("not-json"), http.StatusUnprocessableEntity)
	})
}
