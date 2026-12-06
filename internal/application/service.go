package application

import (
	"context"
	"sync"
	"time"

	"log.analizer/internal/analyzer"
	"log.analizer/internal/domain"
)

type Service struct {
	repository TaskRepository
	nextID     int
	mu         sync.Mutex
	queue      chan int
	workers    sync.WaitGroup
	done       chan struct{}
	stopped    bool
	analyze    func(context.Context, []domain.LogEntry) (domain.AnalysisResult, error)
}

func NewService(repository TaskRepository) *Service {
	return &Service{repository: repository, nextID: 1, done: make(chan struct{}), analyze: analyzer.AnalyzeContext}
}

func (s *Service) Start(workers, capacity int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.stopped {
		return domain.ErrServiceStopped
	}
	if s.queue != nil {
		return domain.ErrServiceStarted
	}
	if workers < 2 || capacity < 1 {
		return domain.ErrPoolConfig
	}
	s.queue = make(chan int, capacity)
	s.workers.Add(workers)
	for i := 0; i < workers; i++ {
		go s.work()
	}
	return nil
}

func (s *Service) CreateTask(input []domain.LogEntry) (domain.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if len(input) == 0 {
		return domain.Task{}, domain.ErrEmptyInput
	}
	task := domain.Task{ID: s.nextID, Input: append([]domain.LogEntry(nil), input...), Status: domain.StatusPending}
	if err := s.repository.Create(task); err != nil {
		return domain.Task{}, err
	}
	s.nextID++
	return task, nil
}

func (s *Service) CreateAndSubmit(ctx context.Context, input []domain.LogEntry) (domain.Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return domain.Task{}, err
	}
	if s.stopped {
		return domain.Task{}, domain.ErrServiceStopped
	}
	if s.queue == nil {
		return domain.Task{}, domain.ErrServiceNotStarted
	}
	if len(input) == 0 {
		return domain.Task{}, domain.ErrEmptyInput
	}
	if len(s.queue) == cap(s.queue) {
		return domain.Task{}, domain.ErrQueueFull
	}
	task := domain.Task{ID: s.nextID, Input: input, Status: domain.StatusQueued}
	if err := s.repository.Create(task); err != nil {
		return domain.Task{}, err
	}
	s.nextID++
	s.queue <- task.ID
	return task, nil
}

func (s *Service) GetTask(id int) (domain.Task, error) {
	return s.repository.Get(id)
}

func (s *Service) SubmitTask(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.stopped {
		return domain.ErrServiceStopped
	}
	if s.queue == nil {
		return domain.ErrServiceNotStarted
	}
	task, err := s.repository.Get(id)
	if err != nil {
		return err
	}
	if task.Status != domain.StatusPending {
		return domain.ErrTaskInvalidStatus
	}
	if len(s.queue) == cap(s.queue) {
		return domain.ErrQueueFull
	}
	task.Status = domain.StatusQueued
	if err := s.repository.Update(task); err != nil {
		return err
	}
	s.queue <- id
	return nil
}

func (s *Service) ProcessTask(id int) (domain.Task, error) {
	return s.process(id, domain.StatusPending)
}

func (s *Service) process(id int, expected domain.TaskStatus) (domain.Task, error) {
	s.mu.Lock()
	if expected == domain.StatusPending && s.stopped {
		s.mu.Unlock()
		return domain.Task{}, domain.ErrServiceStopped
	}
	task, err := s.repository.Get(id)
	if err != nil {
		s.mu.Unlock()
		return domain.Task{}, err
	}
	if task.Status != expected {
		s.mu.Unlock()
		return domain.Task{}, domain.ErrTaskInvalidStatus
	}
	task.Status = domain.StatusProcessing
	err = s.repository.Update(task)
	s.mu.Unlock()
	if err != nil {
		return domain.Task{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	result, processErr := s.analyze(ctx, task.Input)
	if processErr == nil {
		processErr = ctx.Err()
	}
	cancel()
	task.Status = domain.StatusCompleted
	if processErr != nil {
		task.Status = domain.StatusFailed
		task.Error = processErr.Error()
	} else {
		task.Result = &result
	}
	if err := s.repository.Update(task); err != nil {
		return domain.Task{}, err
	}
	return task, processErr
}

func (s *Service) work() {
	defer s.workers.Done()
	for id := range s.queue {
		s.process(id, domain.StatusQueued)
	}
}

func (s *Service) StopAccepting() {
	s.mu.Lock()
	if !s.stopped {
		s.stopped = true
		if s.queue != nil {
			close(s.queue)
		}
		go func() { s.workers.Wait(); close(s.done) }()
	}
	s.mu.Unlock()
}

func (s *Service) Shutdown() { s.StopAccepting(); <-s.done }

func (s *Service) Wait(ctx context.Context) error {
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
