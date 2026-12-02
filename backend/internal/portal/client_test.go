package portal

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestLoginSessionIsolationAndFailedAttemptCleanup(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/index/auth/auth_academico.asp":
			_ = r.ParseForm()
			if r.Form.Get("senha") != "valid" {
				http.Redirect(w, r, "/index/login.php?erro=1", http.StatusFound)
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "userName", Value: "Aluno", Path: "/"})
			http.Redirect(w, r, "/ambiente_aluno/ambiente_estudante.asp", http.StatusFound)
		case "/ambiente_aluno/ambiente_estudante.asp":
			c, err := r.Cookie("userName")
			if err != nil || c.Value != "Aluno" {
				http.Redirect(w, r, "/index/session_abandon.asp", http.StatusFound)
				return
			}
			_, _ = w.Write([]byte("<html>BOM DIA ALUNO</html>"))
		case "/ambiente_aluno/huge.pdf":
			w.Header().Set("Content-Length", "20971520")
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	mgr := NewManager(srv.URL, nil)
	ctx := context.Background()

	// Failed login for unknown RA must not retain a session in memory.
	if _, _, err := mgr.Login(ctx, "9999999", "wrong", "alunograd"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
	if len(mgr.sessions) != 0 {
		t.Fatalf("expected 0 sessions after failed login, got %d", len(mgr.sessions))
	}

	// Valid login caches session.
	if _, _, err := mgr.Login(ctx, "1234567", "valid", "alunograd"); err != nil {
		t.Fatalf("valid login failed: %v", err)
	}
	mgr.mu.RLock()
	origJar := mgr.sessions["1234567"].jar
	mgr.mu.RUnlock()

	// Wrong-password login attempt for existing RA must not wipe active session jar.
	if _, _, err := mgr.Login(ctx, "1234567", "wrong", "alunograd"); !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials on wrong password, got %v", err)
	}
	mgr.mu.RLock()
	afterJar := mgr.sessions["1234567"].jar
	mgr.mu.RUnlock()
	if origJar != afterJar {
		t.Fatal("failed login attempt replaced active session cookie jar")
	}

	// File >16 MiB must return ErrFileTooLarge instead of truncating.
	if _, _, _, _, err := mgr.FetchRaw(ctx, "1234567", "/ambiente_aluno/huge.pdf"); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge, got %v", err)
	}
}
