package workers

import (
	"context"
	"log/slog"
	"sync"
)

// DocumentTask is an asynchronous job executed by the worker queue.
type DocumentTask func(ctx context.Context) error

// DocumentQueue executes document upload tasks asynchronously in a worker pool.
type DocumentQueue struct {
	tasks  chan DocumentTask
	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
	log    *slog.Logger
}

// NewDocumentQueue initializes the task channel and lifecycle contexts.
func NewDocumentQueue(bufferSize int, log *slog.Logger) *DocumentQueue {
	if bufferSize <= 0 {
		bufferSize = 100
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &DocumentQueue{
		tasks:  make(chan DocumentTask, bufferSize),
		ctx:    ctx,
		cancel: cancel,
		log:    log,
	}
}

// Start begins processing tasks in the queue.
func (q *DocumentQueue) Start(concurrency int) {
	if concurrency <= 0 {
		concurrency = 1
	}

	for i := 0; i < concurrency; i++ {
		q.wg.Add(1)
		go func(workerID int) {
			defer q.wg.Done()
			for {
				select {
				case <-q.ctx.Done():
					return
				case task, ok := <-q.tasks:
					if !ok {
						return
					}
					if err := task(q.ctx); err != nil {
						q.log.Error("document background task execution failed",
							slog.Int("worker_id", workerID),
							slog.Any("error", err),
						)
					}
				}
			}
		}(i + 1)
	}
}

// Enqueue submits a task for background processing. Returns false if the queue is shutting down.
func (q *DocumentQueue) Enqueue(task DocumentTask) bool {
	select {
	case <-q.ctx.Done():
		return false
	case q.tasks <- task:
		return true
	}
}

// Stop terminates worker routines and waits for active tasks to finish.
func (q *DocumentQueue) Stop() {
	q.cancel()
	close(q.tasks)
	q.wg.Wait()
}
