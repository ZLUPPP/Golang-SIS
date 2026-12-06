package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"

	"log.analizer/internal/domain"
)

type Tasks interface {
	CreateAndSubmit(context.Context, []domain.LogEntry) (domain.Task, error)
	GetTask(int) (domain.Task, error)
}

type response struct {
	ID     int                    `json:"id"`
	Status domain.TaskStatus      `json:"status"`
	Result *domain.AnalysisResult `json:"result,omitempty"`
	Error  string                 `json:"error,omitempty"`
}

func write(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func problem(w http.ResponseWriter, status int, message string) {
	write(w, status, map[string]string{"error": message})
}

func Handler(tasks Tasks) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /tasks", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Entries []domain.LogEntry `json:"entries"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || dec.Decode(new(any)) != io.EOF {
			problem(w, 400, "expected one JSON object up to 1 MiB")
			return
		}
		if len(body.Entries) == 0 {
			problem(w, 400, "entries must contain logs")
			return
		}
		for _, entry := range body.Entries {
			if (entry.Level != domain.LevelInfo && entry.Level != domain.LevelWarn && entry.Level != domain.LevelError) || strings.TrimSpace(entry.Message) == "" {
				problem(w, 400, "each entry needs INFO, WARN or ERROR and a message")
				return
			}
		}
		task, err := tasks.CreateAndSubmit(r.Context(), body.Entries)
		if err != nil {
			status := http.StatusInternalServerError
			switch {
			case errors.Is(err, domain.ErrQueueFull):
				status = http.StatusTooManyRequests
			case errors.Is(err, domain.ErrServiceStopped), errors.Is(err, domain.ErrServiceNotStarted):
				status = http.StatusServiceUnavailable
			case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
				status = http.StatusRequestTimeout
			}
			problem(w, status, err.Error())
			return
		}
		w.Header().Set("Location", "/tasks/"+strconv.Itoa(task.ID))
		write(w, 202, response{ID: task.ID, Status: task.Status})
	})
	mux.HandleFunc("GET /tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.Atoi(r.PathValue("id"))
		if err != nil || id < 1 {
			problem(w, 400, "expected a positive task ID")
			return
		}
		task, err := tasks.GetTask(id)
		if errors.Is(err, domain.ErrTaskNotFound) {
			problem(w, 404, err.Error())
			return
		}
		if err != nil {
			problem(w, 500, err.Error())
			return
		}
		write(w, 200, response{ID: id, Status: task.Status, Result: task.Result, Error: task.Error})
	})
	return mux
}
