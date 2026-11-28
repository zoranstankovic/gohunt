package server_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/zoranstankovic/gohunt/internal/server"
)

type stubPinger struct {
	err error
}

func (s stubPinger) Ping(_ context.Context) error {
	return s.err
}

func TestHealthz_OK(t *testing.T) {
	e := server.New(stubPinger{}, fstest.MapFS{})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestHealthz_DBUnavailable(t *testing.T) {
	e := server.New(stubPinger{err: errors.New("connection refused")}, fstest.MapFS{})

	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d (body: %s)", rec.Code, rec.Body.String())
	}
}

func TestHome_RendersTemplPageWithTailwind(t *testing.T) {
	e := server.New(stubPinger{}, fstest.MapFS{})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Errorf("expected text/html Content-Type, got %q", ct)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<!doctype html>") && !strings.Contains(body, "<!DOCTYPE html>") {
		t.Errorf("expected HTML doctype in response body")
	}
	if !strings.Contains(body, `/static/css/output.css`) {
		t.Errorf("expected Tailwind stylesheet link in response body")
	}
	if !strings.Contains(body, "GoHunt") {
		t.Errorf("expected GoHunt heading/title in response body")
	}
}

func TestStatic_ServesStylesheet(t *testing.T) {
	staticFS := fstest.MapFS{
		"css/output.css": &fstest.MapFile{Data: []byte("body { margin: 0; }")},
	}
	e := server.New(stubPinger{}, staticFS)

	req := httptest.NewRequest(http.MethodGet, "/static/css/output.css", nil)
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "margin: 0") {
		t.Errorf("unexpected CSS body: %q", rec.Body.String())
	}
}
