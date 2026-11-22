package storage

import (
	"log.analizer/internal/domain"
	"sync"
)

type MemoryRepository struct {
	mu    sync.RWMutex
	tasks map[int]domain.Task
}

func NewMemoryRepository() *MemoryRepository {
	return &MemoryRepository{tasks: make(map[int]domain.Task)}
}

func (r *MemoryRepository) Create(task domain.Task) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.tasks[task.ID]
	if ok {
		return domain.ErrTaskAlreadyExists
	}

	r.tasks[task.ID] = copyTask(task)
	return nil
}

func (r *MemoryRepository) Get(id int) (domain.Task, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	val, ok := r.tasks[id]
	if !ok {
		return domain.Task{}, domain.ErrTaskNotFound
	}
	return copyTask(val), nil
}

func (r *MemoryRepository) Update(task domain.Task) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.tasks[task.ID]
	if !ok {
		return domain.ErrTaskNotFound
	}

	r.tasks[task.ID] = copyTask(task)
	return nil
}

func copyTask(task domain.Task) domain.Task {
	task.Input = append([]domain.LogEntry(nil), task.Input...)
	if task.Result != nil {
		result := *task.Result
		task.Result = &result
	}
	return task
}
