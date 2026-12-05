package integration

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/hibiken/asynq"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/app/repository"
	"github.com/GodzGit/Antri.in/worker"
)

type antreanPalsu struct {
	terkirim []string
	gagal    map[string]bool
	mati     bool
}

func (a *antreanPalsu) EnqueueContext(_ context.Context, _ *asynq.Task, opts ...asynq.Option) (*asynq.TaskInfo, error) {
	id := ""
	for _, o := range opts {
		if o.Type() == asynq.TaskIDOpt {
			id = o.Value().(string)
		}
	}
	if a.gagal[id] {
		return nil, errors.New("enqueue ditolak")
	}
	a.terkirim = append(a.terkirim, id)
	return &asynq.TaskInfo{ID: id}, nil
}

func (a *antreanPalsu) Ping() error {
	if a.mati {
		return errors.New("redis mati")
	}
	return nil
}

type barisOutbox struct {
	status   string
	attempts int
	adaError bool
}

func bacaOutbox(t *testing.T, pool *pgxpool.Pool) map[int64]barisOutbox {
	t.Helper()
	rows, err := pool.Query(konteks(t), `SELECT id, status, attempts, last_error IS NOT NULL FROM outbox`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()

	hasil := map[int64]barisOutbox{}
	for rows.Next() {
		var id int64
		var b barisOutbox
		if err := rows.Scan(&id, &b.status, &b.attempts, &b.adaError); err != nil {
			t.Fatal(err)
		}
		hasil[id] = b
	}
	return hasil
}

func relayDB(pool *pgxpool.Pool, q worker.Enqueuer) *worker.Relay {
	return worker.NewRelay(repository.NewOutboxRepository(pool), repository.NewTxManager(pool), q,
		slog.New(slog.NewTextHandler(io.Discard, nil)), 0, 50)
}

func TestRelayMenandaiFailedTanpaMenahanEventLain(t *testing.T) {
	pool := postgresUji(t, "000010_create_outbox.up.sql")
	ctx := konteks(t)
	outbox := repository.NewOutboxRepository(pool)

	isi := []struct {
		tipe    string
		payload any
	}{
		{model.EventTiketDiambil, map[string]int{"tiket_id": 1}},
		{"tiket.tidak_dikenal", map[string]int{"tiket_id": 2}},
		{model.EventTiketDipanggil, map[string]int{"tiket_id": 3}},
		{model.EventTiketSelesai, map[string]int{"tiket_id": 4}},
	}
	for _, e := range isi {
		if err := outbox.Insert(ctx, nil, e.tipe, e.payload); err != nil {
			t.Fatal(err)
		}
	}

	q := &antreanPalsu{gagal: map[string]bool{"outbox-3": true}}
	r := relayDB(pool, q)

	sent, err := r.RelayOnce(ctx)
	if err == nil {
		t.Fatal("mau error untuk event 2 dan 3")
	}
	if sent != 2 {
		t.Fatalf("terkirim = %d, mau 2 (event 1 dan 4)", sent)
	}

	b := bacaOutbox(t, pool)
	if b[1].status != model.OutboxProcessed || b[4].status != model.OutboxProcessed {
		t.Fatalf("event 1 dan 4 harus processed: %+v", b)
	}
	if b[2].status != model.OutboxFailed || !b[2].adaError {
		t.Fatalf("event tipe tidak dikenal harus langsung failed: %+v", b[2])
	}
	if b[3].status != model.OutboxPending || b[3].attempts != 1 || !b[3].adaError {
		t.Fatalf("event 3 harus tetap pending dengan 1 percobaan: %+v", b[3])
	}

	for i := 2; i <= worker.MaksPercobaanOutbox; i++ {
		_, _ = r.RelayOnce(ctx)
	}
	b = bacaOutbox(t, pool)
	if b[3].status != model.OutboxFailed || b[3].attempts != worker.MaksPercobaanOutbox {
		t.Fatalf("event 3 harus failed setelah %d percobaan: %+v", worker.MaksPercobaanOutbox, b[3])
	}

	sent, err = r.RelayOnce(ctx)
	if err != nil || sent != 0 {
		t.Fatalf("event failed tidak boleh diambil lagi: sent=%d err=%v", sent, err)
	}
	if len(q.terkirim) != 2 {
		t.Fatalf("enqueue = %v, mau hanya outbox-1 dan outbox-4", q.terkirim)
	}
}

func TestRelayRedisMatiTidakMengubahOutbox(t *testing.T) {
	pool := postgresUji(t, "000010_create_outbox.up.sql")
	ctx := konteks(t)
	if err := repository.NewOutboxRepository(pool).Insert(ctx, nil, model.EventTiketDiambil, map[string]int{"tiket_id": 1}); err != nil {
		t.Fatal(err)
	}

	for range worker.MaksPercobaanOutbox + 1 {
		if _, err := relayDB(pool, &antreanPalsu{mati: true}).RelayOnce(ctx); err == nil {
			t.Fatal("mau error saat redis mati")
		}
	}

	b := bacaOutbox(t, pool)[1]
	if b.status != model.OutboxPending || b.attempts != 0 {
		t.Fatalf("outbox harus utuh saat redis mati: %+v", b)
	}
}

func TestRelayDuaWorkerTidakMengirimGanda(t *testing.T) {
	pool := postgresUji(t, "000010_create_outbox.up.sql")
	ctx := konteks(t)
	outbox := repository.NewOutboxRepository(pool)
	for i := range 100 {
		if err := outbox.Insert(ctx, nil, model.EventTiketDiambil, map[string]int{"tiket_id": i}); err != nil {
			t.Fatal(err)
		}
	}

	q1, q2 := &antreanPalsu{}, &antreanPalsu{}
	r1, r2 := relayDB(pool, q1), relayDB(pool, q2)
	selesai := make(chan error, 2)
	jalankan := func(r *worker.Relay) {
		for {
			n, err := r.RelayOnce(ctx)
			if err != nil || n == 0 {
				selesai <- err
				return
			}
		}
	}
	go jalankan(r1)
	go jalankan(r2)
	for range 2 {
		if err := <-selesai; err != nil {
			t.Fatal(err)
		}
	}

	dilihat := map[string]bool{}
	for _, id := range append(q1.terkirim, q2.terkirim...) {
		if dilihat[id] {
			t.Fatalf("%s dikirim dua kali", id)
		}
		dilihat[id] = true
	}
	if len(dilihat) != 100 {
		t.Fatalf("terkirim %d event, mau 100", len(dilihat))
	}
}
