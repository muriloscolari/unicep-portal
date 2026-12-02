package d2l

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestD2LClientPassiveFlow(t *testing.T) {
	var loginCalls atomic.Int32
	var mutatingCalls atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("/d2l/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "d2lSameSiteCanaryA", Value: "1", Path: "/"})
		_, _ = w.Write([]byte("<html>login</html>"))
	})
	mux.HandleFunc("/d2l/lp/auth/login/login.d2l", func(w http.ResponseWriter, r *http.Request) {
		loginCalls.Add(1)
		_ = r.ParseForm()
		if r.Form.Get("userName") != "1234567" || r.Form.Get("password") != "secret-pass" {
			http.Redirect(w, r, "/d2l/login?failed=1", http.StatusFound)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "d2lSessionVal", Value: "valid-sess", Path: "/"})
		http.Redirect(w, r, "/d2l/home", http.StatusFound)
	})
	mux.HandleFunc("/d2l/home", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>home</html>"))
	})

	requireSess := func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method != http.MethodGet {
			mutatingCalls.Add(1)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return false
		}
		c, err := r.Cookie("d2lSessionVal")
		if err != nil || c.Value != "valid-sess" {
			http.Redirect(w, r, "/d2l/login?sessionExpired=1", http.StatusFound)
			return false
		}
		return true
	}

	mux.HandleFunc("/d2l/api/lp/1.0/users/whoami", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`{"Identifier":"10001","FirstName":"ALUNO","LastName":"EXEMPLO","UniqueName":"1234567"}`))
	})
	mux.HandleFunc("/d2l/le/manageCourses/api/mysemesters", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`[{"OrgUnitId":"48648","Name":"2/2026","Code":"2/2026"}]`))
	})
	mux.HandleFunc("/d2l/le/manageCourses/api/mycourses", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`{"Courses":[{"OrgUnitId":"50001","Name":"DESENVOLVIMENTO WEB","Code":"DSW","IsActive":true,"SemesterName":"2/2026","CanAccessCourse":true},{"OrgUnitId":"50002","Name":"MCTI","Code":"MCTI","IsActive":true,"SemesterName":"1/2026","CanAccessCourse":true}]}`))
	})
	mux.HandleFunc("/d2l/le/1.74/50002/", http.NotFound)
	mux.HandleFunc("/d2l/api/le/1.74/50002/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`[{"Id":999,"Name":"Planilha com grafico","DueDate":"2026-03-23T23:59:00Z"}]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/6606/news/", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`[{"Id":1,"Title":"Aviso Geral","Body":{"Text":"","Html":"<p>Olá <b>alunos</b><script>alert(1)</script></p>"},"StartDate":"2026-11-10T10:00:00Z"}]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/news/", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`[{"Id":2,"Title":"Prova P2","Body":{"Text":"Estudem capítulo 3"},"StartDate":"2026-11-12T10:00:00Z"}]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/calendar/events/myEvents/", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		if r.URL.Query().Get("orgUnitIdsCSV") == "" {
			http.Error(w, "missing orgUnitIdsCSV", http.StatusBadRequest)
			return
		}
		_, _ = w.Write([]byte(`{"Objects":[{"CalendarEventId":99,"OrgUnitId":50001,"Title":"Entrega Trabalho","StartDateTime":"2026-11-20T23:59:00Z"}]}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`[
			{"Id":10,"Name":"Trabalho 1","CustomInstructions":{"Text":"","Html":"<p>Enviar PDF</p>"},"DueDate":"2026-11-20T23:59:00Z","Attachments":[{"FileId":77,"FileName":"enunciado.pdf","Size":2048}],"Assessment":{"ScoreDenominator":10.0}},
			{"Id":11,"Name":"Trabalho Expirado","CustomInstructions":{"Text":"Prazo encerrado"},"DueDate":"2020-01-10T23:59:00Z","Attachments":[]}
		]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/dropbox/folders/10/submissions/", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`[{"Status":3,"Feedback":{"Score":9.5,"Feedback":{"Text":"Excelente"}},"Submissions":[{"Id":55,"SubmissionDate":"2026-11-14T18:00:00Z","Files":[{"FileId":88,"FileName":"entrega.pdf","Size":1024,"IsDeleted":false},{"FileId":89,"FileName":"antigo.pdf","Size":512,"IsDeleted":true}]}]}]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/dropbox/folders/10/submissions/55/files/88", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		w.Header().Set("Content-Disposition", `attachment; filename="entrega.pdf"`)
		_, _ = w.Write([]byte("%PDF-1.4-SUB"))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/dropbox/folders/11/submissions/", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/content/toc", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`{"Modules":[{"ModuleId":1,"Title":"Unidade 1","Topics":[{"TopicId":501,"Title":"Slides Aula 1","TypeIdentifier":"File","Url":"/content/enforced/50001-DSW/aula1.pdf","Unread":true}],"Modules":[]}]}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/grades/values/myGradeValues/", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`[{"GradeObjectIdentifier":"1","GradeObjectName":"Trabalho 1","PointsNumerator":9.5,"PointsDenominator":10,"DisplayedGrade":"9.5 / 10"}]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/quizzes/", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`{"Objects":[{"QuizId":301,"Name":"Quiz 1","Description":{"Text":{"Text":"Revisão"}},"IsActive":true}]}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/discussions/forums/", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`[{"ForumId":401,"Name":"Dúvidas","Description":{"Text":"Canal de dúvidas"}}]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/calendar/events/", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/content/topics/501/file", func(w http.ResponseWriter, r *http.Request) {
		if !requireSess(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write([]byte("%PDF-1.4"))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	mgr := NewManager(srv.URL, func(ra string) (string, error) {
		if ra == "1234567" {
			return "secret-pass", nil
		}
		return "wrong", nil
	})

	ctx := context.Background()
	ov, err := mgr.GetOverview(ctx, "1234567")
	if err != nil {
		t.Fatalf("GetOverview failed: %v", err)
	}
	if ov.UserName != "ALUNO EXEMPLO" || len(ov.Courses) != 2 || len(ov.UpcomingAssignments) != 1 {
		t.Fatalf("unexpected overview: %+v", ov)
	}
	if ov.UpcomingAssignments[0].Status != "graded" || ov.UpcomingAssignments[0].Score == nil || *ov.UpcomingAssignments[0].Score != 9.5 {
		t.Fatalf("unexpected assignment status: %+v", ov.UpcomingAssignments[0])
	}
	subFiles := ov.UpcomingAssignments[0].SubmittedFiles
	wantSubPath := "/d2l/api/le/1.74/50001/dropbox/folders/10/submissions/55/files/88"
	if len(subFiles) != 1 || subFiles[0].FileID != 88 || subFiles[0].DownloadPath != wantSubPath {
		t.Fatalf("expected 1 active submitted file with DownloadPath %q, got %+v", wantSubPath, subFiles)
	}
	subRaw, subCT, _, err := mgr.FetchRaw(ctx, "1234567", subFiles[0].DownloadPath)
	if err != nil || string(subRaw) != "%PDF-1.4-SUB" || subCT != "application/pdf" {
		t.Fatalf("unexpected FetchRaw submission result: err=%v ct=%q raw=%q", err, subCT, string(subRaw))
	}
	if len(ov.Announcements) != 2 || strings.Contains(ov.Announcements[1].Body, "alert") {
		t.Fatalf("unexpected sanitized announcements: %+v", ov.Announcements)
	}

	detail, err := mgr.GetCourseDetail(ctx, "1234567", 50001)
	if err != nil {
		t.Fatalf("GetCourseDetail failed: %v", err)
	}
	if len(detail.Assignments) != 2 || detail.Assignments[1].Status != "expired" || detail.Assignments[1].StatusLabel != "Encerrada" {
		t.Fatalf("expected expired past-due assignment in detail: %+v", detail.Assignments)
	}
	if len(detail.Modules) != 1 || detail.Modules[0].Topics[0].DownloadPath == "" {
		t.Fatalf("unexpected modules: %+v", detail.Modules)
	}
	if len(detail.Grades) != 1 || len(detail.Quizzes) != 1 || len(detail.Discussions) != 1 {
		t.Fatalf("expected grades, quizzes, discussions populated: %+v", detail)
	}

	raw, ct, _, err := mgr.FetchRaw(ctx, "1234567", detail.Modules[0].Topics[0].DownloadPath)
	if err != nil || string(raw) != "%PDF-1.4" || ct != "application/pdf" {
		t.Fatalf("unexpected FetchRaw result: err=%v ct=%q len=%d", err, ct, len(raw))
	}

	if mutatingCalls.Load() != 0 {
		t.Fatalf("expected zero non-GET API calls, got %d", mutatingCalls.Load())
	}
	if loginCalls.Load() != 1 {
		t.Fatalf("expected cached session with 1 login, got %d", loginCalls.Load())
	}

	// Wrong credentials must return ErrInvalidCredentials.
	_, err = mgr.GetOverview(ctx, "9999999")
	if !errors.Is(err, ErrInvalidCredentials) {
		t.Fatalf("expected ErrInvalidCredentials, got %v", err)
	}
}

func TestIsAllowedFilePath(t *testing.T) {
	allowed := []string{
		"/d2l/api/le/1.74/50001/content/topics/501/file?stream=false",
		"/d2l/api/le/1.74/50001/news/10/attachments/77",
		"/d2l/api/le/1.74/50001/dropbox/folders/10/attachments/77",
		"/d2l/api/le/1.74/50001/dropbox/folders/10/submissions/55/files/88",
		"/content/enforced/50001-DSW/aula1.pdf?ou=50001",
	}
	for _, p := range allowed {
		if !IsAllowedFilePath(p) {
			t.Errorf("expected path %q to be allowed", p)
		}
	}

	blocked := []string{
		"",
		"https://evil.example/file.pdf",
		"/d2l/api/le/1.74/50001/dropbox/folders/10/submissions/",
		"/d2l/api/le/1.74/50001/dropbox/folders/10/submissions/55/files/88/markAsRead",
		"/d2l/api/le/1.74/50001/dropbox/folders/10/submissions/0/files/88",
		"/d2l/api/le/1.74/50001/dropbox/folders/10/submissions/abc/files/88",
		"/d2l/api/le/1.74/50001/dropbox/folders/10/submissions/55/files/",
		"/d2l/api/le/1.74/50001/news/10/attachments/77/extra",
		"/d2l/api/le/1.74/50001/evil/file",
		"/d2l/api/le/1.74/50001/content/../../secret",
		"/d2l/lp/auth/login/login.d2l",
	}
	for _, p := range blocked {
		if IsAllowedFilePath(p) {
			t.Errorf("expected path %q to be blocked", p)
		}
	}
}

func TestD2LReloginPartialUnknownAndTooLarge(t *testing.T) {
	var loginCalls atomic.Int32
	var forceUnauth atomic.Bool

	mux := http.NewServeMux()
	mux.HandleFunc("/d2l/login", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("login"))
	})
	mux.HandleFunc("/d2l/lp/auth/login/login.d2l", func(w http.ResponseWriter, r *http.Request) {
		loginCalls.Add(1)
		http.SetCookie(w, &http.Cookie{Name: "d2lSessionVal", Value: "s" + string(rune('0'+loginCalls.Load())), Path: "/"})
		http.Redirect(w, r, "/d2l/home", http.StatusFound)
	})
	mux.HandleFunc("/d2l/home", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/d2l/api/lp/1.0/users/whoami", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Identifier":"10001","FirstName":"ALUNO","LastName":"EXEMPLO"}`))
	})
	mux.HandleFunc("/d2l/le/manageCourses/api/mysemesters", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"OrgUnitId":"48648","Name":"2/2026","Code":"2/2026"}]`))
	})
	mux.HandleFunc("/d2l/le/manageCourses/api/mycourses", func(w http.ResponseWriter, r *http.Request) {
		if forceUnauth.Swap(false) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"Courses":[
			{"OrgUnitId":"100","Name":"Course OK","Code":"C1","IsActive":true,"SemesterName":"2/2026","CanAccessCourse":true},
			{"OrgUnitId":"200","Name":"Course Fail","Code":"C2","IsActive":true,"SemesterName":"2/2026","CanAccessCourse":true}
		]}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/6606/news/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/calendar/events/myEvents/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Objects":[]}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/100/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/100/news/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/200/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("/d2l/api/le/1.74/200/news/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/content/enforced/100/huge.pdf", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "20971520")
		w.WriteHeader(http.StatusOK)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	mgr := NewManager(srv.URL, func(string) (string, error) { return "secret", nil })
	ctx := context.Background()

	// Partial course assignment failure sets Complete=false but keeps healthy course data.
	ov, err := mgr.GetOverviewWithOptions(ctx, "1234567", true)
	if err != nil {
		t.Fatalf("expected partial overview to succeed, got %v", err)
	}
	if ov.Complete {
		t.Fatalf("expected Complete=false on partial dropbox failure")
	}

	// Next call hitting 401 on mycourses triggers re-login cleanly.
	forceUnauth.Store(true)
	_, err = mgr.GetOverviewWithOptions(ctx, "1234567", true)
	if err != nil {
		t.Fatalf("expected re-login after 401 to succeed, got %v", err)
	}
	if loginCalls.Load() != 2 {
		t.Fatalf("expected 2 logins (initial + 401 relogin), got %d", loginCalls.Load())
	}

	// Unknown orgUnitId returns ErrCourseNotAvailable.
	if _, err := mgr.GetCourseDetail(ctx, "1234567", 999999); !errors.Is(err, ErrCourseNotAvailable) {
		t.Fatalf("expected ErrCourseNotAvailable for unknown OU, got %v", err)
	}

	// Oversized file returns ErrFileTooLarge.
	if _, _, _, err := mgr.FetchRaw(ctx, "1234567", "/content/enforced/100/huge.pdf"); !errors.Is(err, ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge, got %v", err)
	}
}

func TestParseD2LTimeWithoutOffset(t *testing.T) {
	tm, ok := parseD2LTime("2026-11-20T23:59:00")
	if !ok {
		t.Fatal("expected naive timestamp to parse")
	}
	// America/Sao_Paulo (-03:00): 23:59 local == 02:59Z on 2026-11-21.
	want := "2026-11-21T02:59:00Z"
	if got := tm.UTC().Format("2006-01-02T15:04:05Z"); got != want {
		t.Fatalf("expected %s, got %s", want, got)
	}
}

func TestOptionalTools403And404KeepCompleteTrueAndPickSemesterIgnoresEmptyFuture(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/d2l/login", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("login"))
	})
	mux.HandleFunc("/d2l/lp/auth/login/login.d2l", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "d2lSessionVal", Value: "ok", Path: "/"})
		http.Redirect(w, r, "/d2l/home", http.StatusFound)
	})
	mux.HandleFunc("/d2l/home", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("home"))
	})
	mux.HandleFunc("/d2l/api/lp/1.0/users/whoami", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Identifier":"10001","FirstName":"ALUNO","LastName":"EXEMPLO"}`))
	})
	// Semestre futuro vazio ("1/2027") não deve esconder os cursos de "2/2026".
	mux.HandleFunc("/d2l/le/manageCourses/api/mysemesters", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"OrgUnitId":"50000","Name":"1/2027","Code":"1/2027"},{"OrgUnitId":"48648","Name":"2/2026","Code":"2/2026"}]`))
	})
	mux.HandleFunc("/d2l/le/manageCourses/api/mycourses", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Courses":[
			{"OrgUnitId":"101","Name":"Engenharia","Code":"ENG","IsActive":true,"SemesterName":"2/2026","CanAccessCourse":true},
			{"OrgUnitId":"102","Name":"Sem Dropbox","Code":"SD","IsActive":true,"SemesterName":"2/2026","CanAccessCourse":true}
		]}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/6606/news/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/calendar/events/myEvents/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Objects":[]}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/101/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/101/news/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/101/quizzes/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Objects":[{"QuizId":701,"Name":"Quiz Arquitetura","IsActive":true,"DueDate":"2099-11-25T23:59:00Z"}]}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/101/content/toc", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Modules":[{"ModuleId":1,"Title":"Módulo 1","Topics":[{"TopicId":91,"Title":"Plano.pdf","TypeIdentifier":"File"}],"Modules":[{"ModuleId":2,"Title":"Submódulo A","Topics":[{"TopicId":92,"Title":"Slides.pdf","TypeIdentifier":"File"}],"Modules":[]}]}]}`))
	})
	// Disciplina 102 sem Dropbox (403) e sem Quizzes/TOC (404)
	mux.HandleFunc("/d2l/api/le/1.74/102/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	})
	mux.HandleFunc("/d2l/api/le/1.74/102/news/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/102/quizzes/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/d2l/api/le/1.74/102/content/toc", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	mgr := NewManager(srv.URL, func(string) (string, error) { return "secret", nil })
	ctx := context.Background()

	ov, err := mgr.GetOverviewWithOptions(ctx, "1234567", true)
	if err != nil {
		t.Fatalf("GetOverviewWithOptions failed: %v", err)
	}
	if !ov.Complete {
		t.Fatalf("expected Complete=true when optional tools return 403/404")
	}
	if len(ov.SucceededCourseIDs) != 2 {
		t.Fatalf("expected both courses in SucceededCourseIDs, got %v", ov.SucceededCourseIDs)
	}
	if len(ov.UpcomingQuizzes) != 1 || ov.UpcomingQuizzes[0].OrgUnitID != 101 || ov.UpcomingQuizzes[0].OrgUnitName != "Engenharia" {
		t.Fatalf("unexpected UpcomingQuizzes: %+v", ov.UpcomingQuizzes)
	}

	topics, okIDs, err := mgr.FetchActiveCourseTopics(ctx, "1234567", ov.Courses)
	if err != nil {
		t.Fatalf("FetchActiveCourseTopics failed: %v", err)
	}
	if len(okIDs) != 2 || len(topics) != 2 {
		t.Fatalf("expected 2 topics and 2 okIDs, got topics=%+v okIDs=%v", topics, okIDs)
	}
	if topics[1].ModuleTitle != "Submódulo A" || topics[1].Title != "Slides.pdf" {
		t.Fatalf("unexpected nested submodule topic: %+v", topics[1])
	}

	if semesterSortKey("10/2026") <= semesterSortKey("2/2026") {
		t.Fatalf("expected 10/2026 > 2/2026")
	}
}

func TestRichTextPlainTextNormalizesCarriageReturns(t *testing.T) {
	rt := richText{Text: "Linha 1\r\nLinha 2\rLinha 3\n"}
	got := rt.PlainText()
	want := "Linha 1\nLinha 2\nLinha 3"
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestOverviewResponseMarshalsEmptySlicesAsArraysNotNull(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/d2l/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "d2lSameSiteCanaryA", Value: "1", Path: "/"})
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("/d2l/lp/auth/login/login.d2l", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "d2lSessionVal", Value: "s", Path: "/"})
		http.SetCookie(w, &http.Cookie{Name: "d2lSecureSessionVal", Value: "ss", Path: "/"})
		http.Redirect(w, r, "/d2l/home", http.StatusFound)
	})
	mux.HandleFunc("/d2l/home", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("home"))
	})
	mux.HandleFunc("/d2l/api/lp/1.0/users/whoami", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Identifier":"10001","FirstName":"ALUNO","LastName":"EXEMPLO"}`))
	})
	mux.HandleFunc("/d2l/le/manageCourses/api/mysemesters", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/le/manageCourses/api/mycourses", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Courses":[{"OrgUnitId":"50001","Name":"CALCULO I","Code":"CALC1","IsActive":true,"CanAccessCourse":true}]}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/6606/news/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/calendar/events/myEvents/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Objects":[]}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/news/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/50001/quizzes/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Objects":[]}`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	mgr := NewManager(srv.URL, func(string) (string, error) { return "secret", nil })
	ov, err := mgr.GetOverviewWithOptions(context.Background(), "1234567", true)
	if err != nil {
		t.Fatalf("GetOverviewWithOptions failed: %v", err)
	}

	raw, err := json.Marshal(ov)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}
	payload := string(raw)
	if strings.Contains(payload, ":null") {
		t.Fatalf("expected no null slices in serialized overview, got: %s", payload)
	}
	for _, want := range []string{
		`"semesters":[]`,
		`"upcomingAssignments":[]`,
		`"upcomingQuizzes":[]`,
		`"announcements":[]`,
		`"calendarEvents":[]`,
	} {
		if !strings.Contains(payload, want) {
			t.Fatalf("expected %s in serialized overview, got: %s", want, payload)
		}
	}
}

func newD2LBasicTestMux(loginCalls *atomic.Int32) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/d2l/login", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "d2lSameSiteCanaryA", Value: "1", Path: "/"})
		_, _ = w.Write([]byte("login"))
	})
	mux.HandleFunc("/d2l/lp/auth/login/login.d2l", func(w http.ResponseWriter, r *http.Request) {
		n := int32(1)
		if loginCalls != nil {
			n = loginCalls.Add(1)
		}
		http.SetCookie(w, &http.Cookie{Name: "d2lSessionVal", Value: "sess-" + string(rune('0'+n)), Path: "/"})
		http.Redirect(w, r, "/d2l/home", http.StatusFound)
	})
	mux.HandleFunc("/d2l/home", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("home"))
	})
	mux.HandleFunc("/d2l/api/lp/1.0/users/whoami", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Identifier":"10001","FirstName":"ALUNO","LastName":"EXEMPLO"}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/6606/news/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/calendar/events/myEvents/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Objects":[]}`))
	})
	return mux
}

func TestSubmissionsRetryAndPersistentFailureDoesNotFakeNotSubmitted(t *testing.T) {
	var sub101Calls atomic.Int32
	mux := newD2LBasicTestMux(nil)
	mux.HandleFunc("/d2l/le/manageCourses/api/mysemesters", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"OrgUnitId":"48648","Name":"2/2026","Code":"2/2026"}]`))
	})
	mux.HandleFunc("/d2l/le/manageCourses/api/mycourses", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Courses":[
			{"OrgUnitId":"101","Name":"Transient OK","Code":"C1","IsActive":true,"SemesterName":"2/2026","CanAccessCourse":true},
			{"OrgUnitId":"102","Name":"Persistent Fail","Code":"C2","IsActive":true,"SemesterName":"2/2026","CanAccessCourse":true}
		]}`))
	})
	for _, ou := range []string{"101", "102"} {
		ou := ou
		mux.HandleFunc("/d2l/api/le/1.74/"+ou+"/news/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
		mux.HandleFunc("/d2l/api/le/1.74/"+ou+"/quizzes/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"Objects":[]}`)) })
		mux.HandleFunc("/d2l/api/le/1.74/"+ou+"/content/toc", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"Modules":[]}`)) })
		mux.HandleFunc("/d2l/api/le/1.74/"+ou+"/grades/values/myGradeValues/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
		mux.HandleFunc("/d2l/api/le/1.74/"+ou+"/discussions/forums/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
		mux.HandleFunc("/d2l/api/le/1.74/"+ou+"/calendar/events/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
	}

	mux.HandleFunc("/d2l/api/le/1.74/101/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":10,"Name":"Atividade 1","DueDate":"2099-12-01T23:59:00Z"}]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/101/dropbox/folders/10/submissions/", func(w http.ResponseWriter, r *http.Request) {
		if sub101Calls.Add(1) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(`[{"Status":1,"Submissions":[{"Id":55,"SubmissionDate":"2099-11-15T10:00:00Z","Files":[]}]}]`))
	})

	mux.HandleFunc("/d2l/api/le/1.74/102/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":20,"Name":"Atividade 2","DueDate":"2099-12-01T23:59:00Z"}]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/102/dropbox/folders/20/submissions/", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	mgr := NewManager(srv.URL, func(string) (string, error) { return "secret", nil })
	ctx := context.Background()

	ov, err := mgr.GetOverviewWithOptions(ctx, "1234567", true)
	if err != nil {
		t.Fatalf("expected partial overview to succeed, got %v", err)
	}
	if ov.Complete {
		t.Fatalf("expected Complete=false when course 102 submissions persistently fail")
	}
	if sub101Calls.Load() != 2 {
		t.Fatalf("expected 101 submissions to retry once (2 calls), got %d", sub101Calls.Load())
	}
	if len(ov.UpcomingAssignments) != 1 || ov.UpcomingAssignments[0].OrgUnitID != 101 || ov.UpcomingAssignments[0].Status != "submitted" {
		t.Fatalf("expected only course 101 submitted assignment, got %+v", ov.UpcomingAssignments)
	}
	for _, c := range ov.Courses {
		if c.OrgUnitID == 102 && c.PendingCount != 0 {
			t.Fatalf("expected failed course 102 not to report fake pending count, got %+v", c)
		}
	}

	if _, err := mgr.GetCourseDetail(ctx, "1234567", 102); err == nil {
		t.Fatalf("expected GetCourseDetail to fail when /submissions/ returns persistent 500")
	}
}

func TestSubmissionsSessionExpiredTriggersRelogin(t *testing.T) {
	var loginCalls atomic.Int32
	var expiredOnce atomic.Bool
	expiredOnce.Store(true)

	mux := newD2LBasicTestMux(&loginCalls)
	mux.HandleFunc("/d2l/le/manageCourses/api/mysemesters", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"OrgUnitId":"48648","Name":"2/2026","Code":"2/2026"}]`))
	})
	mux.HandleFunc("/d2l/le/manageCourses/api/mycourses", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Courses":[{"OrgUnitId":"101","Name":"DSW","Code":"DSW","IsActive":true,"SemesterName":"2/2026","CanAccessCourse":true}]}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/101/news/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
	mux.HandleFunc("/d2l/api/le/1.74/101/quizzes/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"Objects":[]}`)) })
	mux.HandleFunc("/d2l/api/le/1.74/101/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":10,"Name":"Atividade","DueDate":"2099-12-01T23:59:00Z"}]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/101/dropbox/folders/10/submissions/", func(w http.ResponseWriter, r *http.Request) {
		if expiredOnce.Swap(false) {
			http.Redirect(w, r, "/d2l/login?sessionExpired=1", http.StatusFound)
			return
		}
		_, _ = w.Write([]byte(`[{"Status":1,"Submissions":[{"Id":90,"SubmissionDate":"2099-11-16T18:00:00Z","Files":[]}]}]`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	mgr := NewManager(srv.URL, func(string) (string, error) { return "secret", nil })
	ov, err := mgr.GetOverview(context.Background(), "1234567")
	if err != nil {
		t.Fatalf("expected re-login and recovery, got err=%v", err)
	}
	if loginCalls.Load() != 2 {
		t.Fatalf("expected 2 logins (initial + relogin on submissions 302), got %d", loginCalls.Load())
	}
	if len(ov.UpcomingAssignments) != 1 || ov.UpcomingAssignments[0].Status != "submitted" {
		t.Fatalf("expected assignment status submitted after relogin, got %+v", ov.UpcomingAssignments)
	}
}

func TestSubmissionsMultiEntryCompletionDateAndHiddenFolder(t *testing.T) {
	mux := newD2LBasicTestMux(nil)
	mux.HandleFunc("/d2l/le/manageCourses/api/mycourses", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Courses":[{"OrgUnitId":"101","Name":"DSW","Code":"DSW","IsActive":true,"SemesterName":"2/2026","CanAccessCourse":true}]}`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/101/content/toc", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"Modules":[]}`)) })
	mux.HandleFunc("/d2l/api/le/1.74/101/grades/values/myGradeValues/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
	mux.HandleFunc("/d2l/api/le/1.74/101/news/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
	mux.HandleFunc("/d2l/api/le/1.74/101/quizzes/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"Objects":[]}`)) })
	mux.HandleFunc("/d2l/api/le/1.74/101/discussions/forums/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
	mux.HandleFunc("/d2l/api/le/1.74/101/calendar/events/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
	mux.HandleFunc("/d2l/api/le/1.74/101/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"Id":10,"Name":"Multi-entity","IsHidden":false,"DueDate":"2099-12-01T23:59:00Z"},
			{"Id":11,"Name":"CompletionDate Only","IsHidden":false,"DueDate":"2099-12-02T23:59:00Z"},
			{"Id":12,"Name":"Oculta","IsHidden":true,"DueDate":"2099-12-03T23:59:00Z"}
		]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/101/dropbox/folders/10/submissions/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[
			{"Status":0,"Submissions":[]},
			{"Status":1,"Submissions":[{"Id":100,"SubmissionDate":"2099-11-16T23:59:00Z","Files":[{"FileId":200,"FileName":"trab.pdf","Size":512,"IsDeleted":false}]}]}
		]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/101/dropbox/folders/11/submissions/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"Status":0,"CompletionDate":"2099-11-15T12:00:00Z","Submissions":[]}]`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	mgr := NewManager(srv.URL, func(string) (string, error) { return "secret", nil })
	detail, err := mgr.GetCourseDetail(context.Background(), "1234567", 101)
	if err != nil {
		t.Fatalf("GetCourseDetail failed: %v", err)
	}
	if len(detail.Assignments) != 2 {
		t.Fatalf("expected 2 visible assignments (hidden folder skipped), got %+v", detail.Assignments)
	}
	if detail.Course.PendingCount != 0 || detail.Course.AssignmentCount != 2 {
		t.Fatalf("expected 0 pending and 2 active, got %+v", detail.Course)
	}
	for _, a := range detail.Assignments {
		if a.Status != "submitted" {
			t.Fatalf("expected assignment %q to be submitted, got %+v", a.Name, a)
		}
	}
}

func TestGetCourseDetailReconcilesCachedOverviewWithoutLeakingOldSemester(t *testing.T) {
	var submittedNow atomic.Bool

	mux := newD2LBasicTestMux(nil)
	mux.HandleFunc("/d2l/le/manageCourses/api/mysemesters", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"OrgUnitId":"48648","Name":"2/2026","Code":"2/2026"},{"OrgUnitId":"48000","Name":"1/2026","Code":"1/2026"}]`))
	})
	mux.HandleFunc("/d2l/le/manageCourses/api/mycourses", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"Courses":[
			{"OrgUnitId":"101","Name":"Desenvolvimento WEB","Code":"DSW","IsActive":true,"SemesterName":"2/2026","CanAccessCourse":true},
			{"OrgUnitId":"102","Name":"Disciplina Antiga","Code":"OLD","IsActive":true,"SemesterName":"1/2026","CanAccessCourse":true}
		]}`))
	})
	for _, ou := range []string{"101", "102"} {
		ou := ou
		mux.HandleFunc("/d2l/api/le/1.74/"+ou+"/content/toc", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"Modules":[]}`)) })
		mux.HandleFunc("/d2l/api/le/1.74/"+ou+"/grades/values/myGradeValues/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
		mux.HandleFunc("/d2l/api/le/1.74/"+ou+"/news/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
		mux.HandleFunc("/d2l/api/le/1.74/"+ou+"/quizzes/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"Objects":[]}`)) })
		mux.HandleFunc("/d2l/api/le/1.74/"+ou+"/discussions/forums/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
		mux.HandleFunc("/d2l/api/le/1.74/"+ou+"/calendar/events/", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`[]`)) })
	}
	mux.HandleFunc("/d2l/api/le/1.74/101/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":10,"Name":"Camadas WEB","DueDate":"2099-12-01T23:59:00Z"}]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/101/dropbox/folders/10/submissions/", func(w http.ResponseWriter, r *http.Request) {
		if submittedNow.Load() {
			_, _ = w.Write([]byte(`[{"Status":1,"Submissions":[{"Id":77,"SubmissionDate":"2099-11-22T20:00:00Z","Files":[]}]}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/102/dropbox/folders/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"Id":20,"Name":"Atividade Antiga","DueDate":"2099-12-01T23:59:00Z"}]`))
	})
	mux.HandleFunc("/d2l/api/le/1.74/102/dropbox/folders/20/submissions/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[]`))
	})

	srv := httptest.NewServer(mux)
	defer srv.Close()

	mgr := NewManager(srv.URL, func(string) (string, error) { return "secret", nil })
	ctx := context.Background()

	ov1, err := mgr.GetOverview(ctx, "1234567")
	if err != nil {
		t.Fatalf("initial GetOverview failed: %v", err)
	}
	if ov1.Courses[0].PendingCount != 1 || len(ov1.UpcomingAssignments) != 1 || ov1.UpcomingAssignments[0].Status != "not_submitted" {
		t.Fatalf("unexpected initial overview: %+v", ov1)
	}

	submittedNow.Store(true)
	detail101, err := mgr.GetCourseDetail(ctx, "1234567", 101)
	if err != nil || detail101.Course.PendingCount != 0 {
		t.Fatalf("expected course 101 PendingCount=0, got detail=%+v err=%v", detail101, err)
	}

	// Within 90s cache TTL, GetOverview must now reflect reconciled 0 pending and submitted status.
	ov2, err := mgr.GetOverview(ctx, "1234567")
	if err != nil {
		t.Fatalf("cached GetOverview after GetCourseDetail failed: %v", err)
	}
	if ov2.Courses[0].PendingCount != 0 || ov2.Courses[0].AssignmentCount != 1 {
		t.Fatalf("expected cached overview course 101 reconciled to PendingCount=0, got %+v", ov2.Courses[0])
	}
	if len(ov2.UpcomingAssignments) != 1 || ov2.UpcomingAssignments[0].Status != "submitted" {
		t.Fatalf("expected cached overview assignment reconciled to submitted, got %+v", ov2.UpcomingAssignments)
	}

	// Opening an older-semester course (1/2026) must NOT inject its assignments into UpcomingAssignments.
	if _, err := mgr.GetCourseDetail(ctx, "1234567", 102); err != nil {
		t.Fatalf("GetCourseDetail(102) failed: %v", err)
	}
	ov3, err := mgr.GetOverview(ctx, "1234567")
	if err != nil {
		t.Fatalf("cached GetOverview after GetCourseDetail(102) failed: %v", err)
	}
	if len(ov3.UpcomingAssignments) != 1 || ov3.UpcomingAssignments[0].OrgUnitID != 101 {
		t.Fatalf("expected old semester course 102 not to leak into UpcomingAssignments, got %+v", ov3.UpcomingAssignments)
	}
}
