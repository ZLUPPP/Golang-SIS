package application

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"log.analizer/internal/analyzer"
	"log.analizer/internal/domain"
	"log.analizer/internal/storage"
)

func createTask(t *testing.T, service *Service, message string) domain.Task {
	t.Helper()
	task, err := service.CreateTask([]domain.LogEntry{{Level: domain.LevelError, Message: message}})
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func waitStarted(t *testing.T, started <-chan struct{}) {
	t.Helper()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start processing")
	}
}

func TestService_WorkerPool(t *testing.T) {
	service := NewService(storage.NewMemoryRepository())
	started := make(chan struct{}, 4)
	release := make(chan struct{})
	service.analyze = func(_ context.Context, input []domain.LogEntry) (domain.AnalysisResult, error) {
		started <- struct{}{}
		<-release
		return analyzer.Analyze(input)
	}
	if err := service.Start(2, 1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	defer close(release)

	first := createTask(t, service, "first")
	second := createTask(t, service, "second")
	third := createTask(t, service, "third")
	fourth := createTask(t, service, "fourth")
	for _, task := range []domain.Task{first, second} {
		if err := service.SubmitTask(task.ID); err != nil {
			t.Fatal(err)
		}
		waitStarted(t, started)
		saved, err := service.GetTask(task.ID)
		if err != nil || saved.Status != domain.StatusProcessing {
			t.Fatalf("expected processing task, got %v, %v", saved, err)
		}
		if err := service.SubmitTask(task.ID); !errors.Is(err, domain.ErrTaskInvalidStatus) {
			t.Fatalf("expected invalid status, got %v", err)
		}
	}
	if err := service.SubmitTask(third.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.SubmitTask(third.ID); !errors.Is(err, domain.ErrTaskInvalidStatus) {
		t.Fatalf("expected invalid status, got %v", err)
	}
	if err := service.SubmitTask(fourth.ID); !errors.Is(err, domain.ErrQueueFull) {
		t.Fatalf("expected full queue, got %v", err)
	}
	for id, status := range map[int]domain.TaskStatus{third.ID: domain.StatusQueued, fourth.ID: domain.StatusPending} {
		task, err := service.GetTask(id)
		if err != nil || task.Status != status {
			t.Fatalf("expected %s, got %v, %v", status, task, err)
		}
	}
	select {
	case <-started:
		t.Fatal("more than two tasks started")
	default:
	}
}

func TestService_ShutdownDrainsQueue(t *testing.T) {
	service := NewService(storage.NewMemoryRepository())
	if err := service.Start(2, 20); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	var tasks []domain.Task
	for i := 0; i < 20; i++ {
		task := createTask(t, service, fmt.Sprintf("error %d", i))
		tasks = append(tasks, task)
		if err := service.SubmitTask(task.ID); err != nil {
			t.Fatal(err)
		}
	}
	service.Shutdown()
	service.Shutdown()
	for _, created := range tasks {
		task, err := service.GetTask(created.ID)
		if err != nil {
			t.Fatal(err)
		}
		if task.Status != domain.StatusCompleted || task.Result == nil {
			t.Fatalf("task not completed: %v", task)
		}
		if task.Result.Total != 1 || task.Result.ErrorCount != 1 || task.Result.MostCommonError != created.Input[0].Message {
			t.Fatalf("incorrect result: %v", task.Result)
		}
	}
	if err := service.SubmitTask(tasks[0].ID); !errors.Is(err, domain.ErrServiceStopped) {
		t.Fatalf("expected stopped service, got %v", err)
	}
	if err := service.Start(2, 1); !errors.Is(err, domain.ErrServiceStopped) {
		t.Fatalf("expected stopped service, got %v", err)
	}
}

func TestService_PoolErrors(t *testing.T) {
	service := NewService(storage.NewMemoryRepository())
	task := createTask(t, service, "test")
	if err := service.SubmitTask(task.ID); !errors.Is(err, domain.ErrServiceNotStarted) {
		t.Fatal(err)
	}
	for _, config := range [][2]int{{1, 1}, {2, 0}, {2, -1}} {
		if err := service.Start(config[0], config[1]); !errors.Is(err, domain.ErrPoolConfig) {
			t.Fatalf("expected invalid configuration, got %v", err)
		}
	}
	if err := service.Start(2, 2); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	if err := service.Start(2, 2); !errors.Is(err, domain.ErrServiceStarted) {
		t.Fatal(err)
	}
	if err := service.SubmitTask(999); !errors.Is(err, domain.ErrTaskNotFound) {
		t.Fatal(err)
	}
	if _, err := service.ProcessTask(task.ID); err != nil {
		t.Fatal(err)
	}
	if err := service.SubmitTask(task.ID); !errors.Is(err, domain.ErrTaskInvalidStatus) {
		t.Fatal(err)
	}
}

func TestService_ProcessingFailure(t *testing.T) {
	service := NewService(storage.NewMemoryRepository())
	service.analyze = func(context.Context, []domain.LogEntry) (domain.AnalysisResult, error) {
		return domain.AnalysisResult{}, domain.ErrEmptyInput
	}
	if err := service.Start(2, 1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	task := createTask(t, service, "test")
	if err := service.SubmitTask(task.ID); err != nil {
		t.Fatal(err)
	}
	service.Shutdown()
	saved, err := service.GetTask(task.ID)
	if err != nil || saved.Status != domain.StatusFailed || saved.Error != domain.ErrEmptyInput.Error() || saved.Result != nil {
		t.Fatalf("expected failed task, got %v, %v", saved, err)
	}
}

func TestService_ConcurrentAccessAndShutdown(t *testing.T) {
	service := NewService(storage.NewMemoryRepository())
	if err := service.Start(2, 100); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	var workers sync.WaitGroup
	ids := make(chan int, 100)
	accepted := make(chan int, 100)
	begin := make(chan struct{})
	for i := 0; i < 100; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-begin
			task := createTask(t, service, "test")
			ids <- task.ID
			err := service.SubmitTask(task.ID)
			if err == nil {
				accepted <- task.ID
			} else if !errors.Is(err, domain.ErrServiceStopped) {
				t.Error(err)
			}
			if _, err := service.GetTask(task.ID); err != nil {
				t.Error(err)
			}
		}()
	}
	for i := 0; i < 2; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-begin
			service.Shutdown()
		}()
	}
	close(begin)
	workers.Wait()
	close(ids)
	close(accepted)
	seen := make(map[int]bool)
	for id := range ids {
		if seen[id] {
			t.Fatalf("duplicate ID: %d", id)
		}
		seen[id] = true
	}
	if len(seen) != 100 {
		t.Fatalf("expected 100 tasks, got %d", len(seen))
	}
	for id := range accepted {
		task, err := service.GetTask(id)
		if err != nil || task.Status != domain.StatusCompleted || task.Result == nil || task.Result.Total != 1 {
			t.Fatalf("accepted task lost: %v, %v", task, err)
		}
	}
}

func TestService_ConcurrentDuplicateSubmission(t *testing.T) {
	service := NewService(storage.NewMemoryRepository())
	if err := service.Start(2, 10); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	task := createTask(t, service, "test")
	var workers sync.WaitGroup
	results := make(chan error, 20)
	for i := 0; i < 20; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			results <- service.SubmitTask(task.ID)
		}()
	}
	workers.Wait()
	close(results)
	accepted := 0
	for err := range results {
		if err == nil {
			accepted++
		} else if !errors.Is(err, domain.ErrTaskInvalidStatus) {
			t.Error(err)
		}
	}
	if accepted != 1 {
		t.Fatalf("expected one submission, got %d", accepted)
	}
	service.Shutdown()
}

func TestService_ReadWhileProcessing(t *testing.T) {
	service := NewService(storage.NewMemoryRepository())
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	service.analyze = func(_ context.Context, input []domain.LogEntry) (domain.AnalysisResult, error) {
		started <- struct{}{}
		<-release
		return analyzer.Analyze(input)
	}
	if err := service.Start(2, 1); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Shutdown)
	defer close(release)
	task := createTask(t, service, "original")
	if err := service.SubmitTask(task.ID); err != nil {
		t.Fatal(err)
	}
	waitStarted(t, started)
	var readers sync.WaitGroup
	for i := 0; i < 10; i++ {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for j := 0; j < 100; j++ {
				saved, err := service.GetTask(task.ID)
				if err != nil {
					t.Error(err)
					return
				}
				if saved.Status != domain.StatusProcessing || saved.Input[0].Message != "original" {
					t.Errorf("unexpected task: %v", saved)
				}
				saved.Input[0].Message = "changed"
			}
		}()
	}
	readers.Wait()
}
