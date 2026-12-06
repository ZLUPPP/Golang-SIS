# Log Analyzer SIS

A console application written in Go for analyzing log entries.

## Features

The application can:

- create log analysis tasks;
- assign a unique ID to each task;
- store multiple tasks in memory;
- retrieve tasks by ID;
- count `INFO`, `WARN`, and `ERROR` log entries;
- find the most common error message;
- store the analysis result;
- track the current task status;
- reject empty input and invalid operations.

## Concurrent Processing

Create tasks with `CreateTask(entries)`, start workers with `Start(2, 10)`,
and submit task IDs with `SubmitTask(id)`. Submission returns without waiting
for analysis. Use `GetTask(id)` to retrieve the current state and result.

The CLI uses 2 workers and a buffered channel with capacity 10.
Each task analyzes one independent set of log entries. Workers are reused.
`Start` requires at least 2 workers and a positive queue capacity.

A full queue returns `ErrQueueFull`; the task stays pending and may be submitted
again. Duplicate submissions and submissions of completed tasks return an error.

Task lifecycle: `pending -> queued -> processing -> completed`.
Analysis errors produce `failed` with an error message and no result.
Failed and completed tasks cannot be submitted again.
`ProcessTask` remains available for synchronous processing of pending tasks.

A service mutex protects task IDs, submission, state claims and channel closure.
Analysis runs outside the mutex. The repository uses an RWMutex and copies input
and result data on reads and writes, so callers cannot mutate stored tasks.

`Shutdown()` stops submissions, closes the queue and waits for workers to finish
all accepted tasks. Workers exit after draining the queue. Concurrent or repeated
shutdown calls are safe. A stopped pool cannot be restarted.
Tasks may still be created and retrieved after shutdown, but cannot be submitted
or processed synchronously.

```text
SubmitTask -> bounded channel -> workers -> analysis -> task storage
GetTask ---------------------------------------------> task storage
```

## Project Structure

```text
cmd/sis/              Application entry point
internal/domain/      Domain models and application errors
internal/analyzer/    Log analysis logic
internal/application/ Application service
internal/storage/     In-memory task repository
```

## Log File Format

The application reads log entries from a text file. Each log entry must be placed on a separate line.

The default format is:

```text
%Y-%m-%d %LEVEL %MESSAGE
```

Example:

```text
2026-10-18 INFO application started
2026-10-18 WARN response is slow
2026-10-18 ERROR connection failed
```

### Supported Format Tokens

| Token | Description |
|---|---|
| `%Y` | Four-digit year |
| `%m` | Two-digit month |
| `%d` | Two-digit day |
| `%H` | Two-digit hour |
| `%M` | Two-digit minute |
| `%S` | Two-digit second |
| `%LEVEL` | Log level: `INFO`, `WARN`, or `ERROR` |
| `%MESSAGE` | Log message |

The date, level, and message tokens are required.

If the time is included, `%H`, `%M`, and `%S` must all be present.

## Command-Line Usage

Run the application with the default format:

```powershell
go run ./cmd/sis -p "test.log"
```

Also works with pipes

```powershell
go build -o la ./cmd/sis
cat test.log | ./la
```

The `-p` flag can be omitted when input is provided through stdin:

```bash
./la < test.log
```

**Use a custom format:**

```powershell
go run ./cmd/sis -p "test.log" -f "%Y-%m-%d [%LEVEL] %MESSAGE"
```

or

```powershell
cat test.log | la -f "%Y-%m-%d [%LEVEL] %MESSAGE"
la -p - -f "%Y-%m-%d [%LEVEL] %MESSAGE" < test.log
```

Display help:

```powershell
go run ./cmd/sis -h
```

## Building

Build the executable:

```powershell
go build -o sis.exe ./cmd/sis
```

Run the compiled application:

```powershell
.\sis.exe -p "test.log"
```

The compiled executable does not require `go run`. All application packages are included in the executable.

## Project Startup

```powershell
go run ./cmd/sis
```

## Project Verification

```powershell
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
go build ./...
```
## HTTP server

Run `go run ./cmd/server` or build with `go build -o server.exe ./cmd/server` and run `.\server.exe`. The default address is `localhost:8080`. Set a different address with `-addr`.

Create a task from PowerShell:

```powershell
Invoke-RestMethod http://localhost:8080/tasks -Method Post -ContentType application/json -Body '{"entries":[{"level":"ERROR","message":"disk full"}]}'
```

Each entry requires a level (INFO, WARN or ERROR) and a nonblank message. The maximum request size is 1 MiB. The server stores the task and submits its ID to the existing queue. It returns HTTP 202 immediately with the state at acceptance:

```json
{"id":1,"status":"queued"}
```

Retrieve it with `Invoke-RestMethod http://localhost:8080/tasks/1`. A completed response looks like:

```json
{"id":1,"status":"completed","result":{"Total":1,"InfoCount":0,"WarnCount":0,"ErrorCount":1,"MostCommonError":"disk full"}}
```

Invalid input returns 400, unknown IDs return 404, a full queue returns 429, and shutdown rejects submissions with 503. Rejected requests do not create tasks.

Request cancellation is checked before admission. Once accepted, each analysis uses its own 30-second timeout starting when processing begins. The analyzer checks the context between entries. A timeout produces a failed task with an error message.

Ctrl+C closes admissions and the queue. The HTTP server finishes active requests while workers drain accepted tasks. Both share a 10-second shutdown deadline. If it expires, the server closes remaining connections, reports the error and exits with a failure status.
