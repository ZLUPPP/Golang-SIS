package domain

import "errors"

var (
	ErrQueueFull         = errors.New("task queue is full")
	ErrServiceStopped    = errors.New("service stopped")
	ErrServiceStarted    = errors.New("service already started")
	ErrServiceNotStarted = errors.New("service not started")
	ErrPoolConfig        = errors.New("at least two workers and a positive queue capacity are required")
	ErrTaskAlreadyExists = errors.New("task already exists")
	ErrTaskNotFound      = errors.New("task not found")
	ErrTaskInvalidStatus = errors.New("task status invalid")
	ErrEmptyInput        = errors.New("empty input")
	ErrLogFormatInvalid  = errors.New("log format invalid")
)
