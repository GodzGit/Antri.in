package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/app/repository"
)

const MaksPercobaanOutbox = 5

var errEventRusak = errors.New("event outbox rusak")

type Enqueuer interface {
	EnqueueContext(ctx context.Context, task *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error)
	Ping() error
}

type outboxStore interface {
	FetchPending(ctx context.Context, db repository.DBTX, limit int) ([]model.Outbox, error)
	MarkProcessed(ctx context.Context, db repository.DBTX, ids []int64) error
	MarkRetry(ctx context.Context, db repository.DBTX, id int64, cause string, maksPercobaan int) (bool, error)
	MarkFailed(ctx context.Context, db repository.DBTX, id int64, cause string) error
}

type txRunner interface {
	WithTx(ctx context.Context, fn func(tx pgx.Tx) error) error
}

type Relay struct {
	outbox   outboxStore
	tx       txRunner
	queue    Enqueuer
	logger   *slog.Logger
	interval time.Duration
	batch    int
	maks     int
}

func NewRelay(outbox outboxStore, tx txRunner, queue Enqueuer, logger *slog.Logger, interval time.Duration, batch int) *Relay {
	return &Relay{outbox: outbox, tx: tx, queue: queue, logger: logger, interval: interval, batch: batch, maks: MaksPercobaanOutbox}
}

func (r *Relay) Run(ctx context.Context) {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()

	for {
		n, err := r.RelayOnce(ctx)
		if err != nil {
			r.logger.Warn("relay tertunda", slog.Int("terkirim", n), slog.String("error", err.Error()))
		} else if n > 0 {
			r.logger.Info("relay selesai", slog.Int("terkirim", n))
		}

		if err == nil && n == r.batch && ctx.Err() == nil {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (r *Relay) RelayOnce(ctx context.Context) (int, error) {
	if err := r.queue.Ping(); err != nil {
		return 0, fmt.Errorf("redis tidak tersedia: %w", err)
	}

	var sent int
	var gagal []error

	err := r.tx.WithTx(ctx, func(tx pgx.Tx) error {
		events, err := r.outbox.FetchPending(ctx, tx, r.batch)
		if err != nil {
			return err
		}

		ids := make([]int64, 0, len(events))
		for _, e := range events {
			err := r.publish(ctx, e)
			if err == nil {
				ids = append(ids, e.ID)
				continue
			}

			gagal = append(gagal, err)
			if errors.Is(err, errEventRusak) {
				if err := r.outbox.MarkFailed(ctx, tx, e.ID, err.Error()); err != nil {
					return err
				}
				r.logger.Error("outbox ditandai failed", slog.Int64("outbox_id", e.ID), slog.String("error", err.Error()))
				continue
			}

			permanen, err2 := r.outbox.MarkRetry(ctx, tx, e.ID, err.Error(), r.maks)
			if err2 != nil {
				return err2
			}
			if permanen {
				r.logger.Error("outbox ditandai failed setelah batas percobaan",
					slog.Int64("outbox_id", e.ID), slog.Int("maks", r.maks), slog.String("error", err.Error()))
			}
		}

		if err := r.outbox.MarkProcessed(ctx, tx, ids); err != nil {
			return err
		}
		sent = len(ids)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return sent, errors.Join(gagal...)
}

func (r *Relay) publish(ctx context.Context, e model.Outbox) error {
	if err := validasiEvent(e); err != nil {
		return err
	}

	task, opts, err := NewOutboxTask(e)
	if err != nil {
		return fmt.Errorf("%w: %v", errEventRusak, err)
	}

	_, err = r.queue.EnqueueContext(ctx, task, opts...)
	if errors.Is(err, asynq.ErrTaskIDConflict) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("enqueue outbox %d: %w", e.ID, err)
	}
	return nil
}

func validasiEvent(e model.Outbox) error {
	switch e.EventType {
	case model.EventTiketDiambil, model.EventTiketDipanggil, model.EventTiketSelesai,
		model.EventTiketDilewati, model.EventTiketDibatalkan:
	default:
		return fmt.Errorf("%w: outbox %d tipe %q tidak dikenal", errEventRusak, e.ID, e.EventType)
	}
	if !json.Valid(e.Payload) {
		return fmt.Errorf("%w: outbox %d payload bukan JSON valid", errEventRusak, e.ID)
	}
	return nil
}
