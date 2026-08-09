package mockbackend

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandler_HealthyByDefault(t *testing.T) {
	handler := NewHandler("b1", NewMode())

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
}

func TestHandler_RootEchoesNameWhenHealthy(t *testing.T) {
	handler := NewHandler("b1", NewMode())

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/orders", nil))

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if !strings.Contains(rec.Body.String(), `"backend":"b1"`) {
		t.Fatalf("body = %q, want it to contain backend name", rec.Body.String())
	}
}

func TestHandler_AdminModeSetToDownFailsHealthz(t *testing.T) {
	m := NewMode()
	handler := NewHandler("b1", m)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/admin/mode", strings.NewReader(`{"mode":"down"}`))
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin/mode status = %d, want %d", rec.Code, http.StatusOK)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("healthz status after down = %d, want %d", rec.Code, http.StatusServiceUnavailable)
	}
}

func TestHandler_AdminModeSetToFailingFailsRequestsButNotHealthz(t *testing.T) {
	m := NewMode()
	handler := NewHandler("b1", m)

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/mode", strings.NewReader(`{"mode":"failing"}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("admin/mode status = %d, want %d", rec.Code, http.StatusOK)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("healthz status while failing = %d, want %d", rec.Code, http.StatusOK)
	}

	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/orders", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("root status while failing = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
}

func TestHandler_AdminModeRejectsUnknownMode(t *testing.T) {
	handler := NewHandler("b1", NewMode())

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/admin/mode", strings.NewReader(`{"mode":"sideways"}`)))

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", rec.Code, http.StatusBadRequest)
	}
}
