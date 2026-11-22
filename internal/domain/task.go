package domain

type TaskStatus string

const (
	StatusQueued     TaskStatus = "queued"
	StatusFailed     TaskStatus = "failed"
	StatusPending    TaskStatus = "pending"
	StatusProcessing TaskStatus = "processing"
	StatusCompleted  TaskStatus = "completed"
)

type Task struct {
	Error  string
	ID     int
	Input  []LogEntry
	Status TaskStatus
	Result *AnalysisResult
}
