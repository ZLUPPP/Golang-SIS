package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"log.analizer/internal/analyzer"
	"log.analizer/internal/domain"
	"log.analizer/internal/httpapi"
	"log.analizer/internal/storage"
)

const validBody = `{"entries":[{"level":"ERROR","message":"disk full"}]}`

func request(h http.Handler, ctx context.Context, method, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHTTPPool(t *testing.T) {
	s := NewService(storage.NewMemoryRepository())
	started := make(chan struct{}, 3)
	release := make(chan struct{})
	s.analyze = func(ctx context.Context, input []domain.LogEntry) (domain.AnalysisResult, error) {
		started <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return domain.AnalysisResult{}, ctx.Err()
		}
		return analyzer.AnalyzeContext(ctx, input)
	}
	if err := s.Start(2, 1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Shutdown)
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	h := httpapi.Handler(s)
	ctx := context.Background()
	for _, body := range []string{"{", "{}", "{} {}", `{"entries":[{"level":"???","message":"x"}]}`, `{"entries":[{"level":"INFO"}]}`} {
		if w := request(h, ctx, "POST", "/tasks", body); w.Code != 400 {
			t.Fatal(body, w.Code)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if w := request(h, canceled, "POST", "/tasks", validBody); w.Code != 408 {
		t.Fatal(w.Code)
	}
	if w := request(h, ctx, "GET", "/tasks/99", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w := request(h, ctx, "DELETE", "/tasks", ""); w.Code != 405 {
		t.Fatal(w.Code)
	}
	var locations []string
	for i := 1; i <= 3; i++ {
		reqCtx, end := context.WithCancel(ctx)
		w := request(h, reqCtx, "POST", "/tasks", validBody)
		end()
		var task domain.Task
		if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &task) != nil || task.ID != i || task.Status != domain.StatusQueued {
			t.Fatal(w.Code, w.Body.String())
		}
		locations = append(locations, w.Header().Get("Location"))
		if i <= 2 {
			waitStarted(t, started)
		}
	}
	if w := request(h, ctx, "POST", "/tasks", validBody); w.Code != 429 {
		t.Fatal(w.Code)
	}
	s.StopAccepting()
	if w := request(h, ctx, "POST", "/tasks", validBody); w.Code != 503 {
		t.Fatal(w.Code)
	}
	deadline, stop := context.WithTimeout(ctx, time.Millisecond)
	defer stop()
	if err := s.Wait(deadline); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	unblock()
	s.Shutdown()
	for _, path := range locations {
		w := request(h, ctx, "GET", path, "")
		var task domain.Task
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &task) != nil || task.Status != domain.StatusCompleted || task.Result == nil || task.Result.MostCommonError != "disk full" {
			t.Fatal(w.Code, w.Body.String())
		}
	}
}

func TestConcurrentHTTP(t *testing.T) {
	s := NewService(storage.NewMemoryRepository())
	if err := s.Start(2, 20); err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	h := httpapi.Handler(s)
	var wg sync.WaitGroup
	ids := make(chan int, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := request(h, context.Background(), "POST", "/tasks", validBody)
			var task domain.Task
			if w.Code != 202 || json.Unmarshal(w.Body.Bytes(), &task) != nil {
				t.Error(w.Code, w.Body.String())
				return
			}
			ids <- task.ID
		}()
	}
	wg.Wait()
	close(ids)
	seen := map[int]bool{}
	for id := range ids {
		if id < 1 || seen[id] {
			t.Fatal(id)
		}
		seen[id] = true
	}
}
