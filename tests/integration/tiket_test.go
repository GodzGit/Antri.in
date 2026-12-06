package integration

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/app/repository"
	"github.com/GodzGit/Antri.in/helper"
)

// migrasiTiket adalah seluruh migrasi yang dibutuhkan skenario antrean.
var migrasiTiket = []string{
	"000001_create_roles.up.sql",
	"000002_create_permissions.up.sql",
	"000003_create_role_permissions.up.sql",
	"000004_create_users.up.sql",
	"000005_create_refresh_tokens.up.sql",
	"000006_create_layanan.up.sql",
	"000007_create_loket.up.sql",
	"000008_create_antrean_harian.up.sql",
	"000009_create_tiket.up.sql",
	"000010_create_outbox.up.sql",
}

func tiketDB(t *testing.T) *pgxpool.Pool {
	t.Helper()
	return postgresUji(t, migrasiTiket...)
}

// siapkanData menanam role, sejumlah user pengunjung, dan satu layanan.
// kuota nil berarti layanan tanpa kuota harian.
func siapkanData(t *testing.T, pool *pgxpool.Pool, jumlahUser int, kuota *int) (int64, []int64) {
	t.Helper()
	ctx := konteks(t)

	if _, err := pool.Exec(ctx, `
		INSERT INTO roles (nama) VALUES ('admin'), ('petugas'), ('pengunjung')`); err != nil {
		t.Fatalf("seed role: %v", err)
	}

	userIDs := make([]int64, 0, jumlahUser)
	for i := 0; i < jumlahUser; i++ {
		var id int64
		err := pool.QueryRow(ctx, `
			INSERT INTO users (nama, email, password_hash, role_id)
			VALUES ($1, $1, 'x', (SELECT id FROM roles WHERE nama = 'pengunjung'))
			RETURNING id`, fmt.Sprintf("uji%d@antri.in", i)).Scan(&id)
		if err != nil {
			t.Fatalf("seed user %d: %v", i, err)
		}
		userIDs = append(userIDs, id)
	}

	var layananID int64
	err := pool.QueryRow(ctx, `
		INSERT INTO layanan (kode, nama, jam_buka, jam_tutup, kuota_harian, rata_durasi_menit)
		VALUES ('A', 'Layanan Uji', '08:00', '16:00', $1, 5)
		RETURNING id`, kuota).Scan(&layananID)
	if err != nil {
		t.Fatalf("seed layanan: %v", err)
	}

	return layananID, userIDs
}

func tambahLoket(t *testing.T, pool *pgxpool.Pool, layananID int64, nama string) int64 {
	t.Helper()
	var id int64
	err := pool.QueryRow(konteks(t), `
		INSERT INTO loket (layanan_id, nama, status)
		VALUES ($1, $2, 'buka')
		RETURNING id`, layananID, nama).Scan(&id)
	if err != nil {
		t.Fatalf("seed loket %s: %v", nama, err)
	}
	return id
}

// ambilNomorUji meniru transaksi TiketService.AmbilNomor:
// cek tiket aktif -> naikkan nomor -> cek kuota -> insert tiket -> outbox.
func ambilNomorUji(
	ctx context.Context,
	mgr *repository.TxManager,
	repo *repository.TiketRepository,
	outbox *repository.OutboxRepository,
	layananID, userID int64,
	tanggal time.Time,
	kuota *int,
) error {
	return mgr.WithTx(ctx, func(tx pgx.Tx) error {
		aktif, err := repo.CekTiketAktif(ctx, tx, userID, layananID, tanggal)
		if err != nil {
			return err
		}
		if aktif {
			return helper.Conflict("kamu masih punya tiket aktif untuk layanan ini")
		}

		nomor, err := repo.AmbilNomor(ctx, tx, layananID, tanggal)
		if err != nil {
			return err
		}
		if kuota != nil && nomor > *kuota {
			return helper.NewError(409, "KUOTA_HABIS", "Kuota layanan hari ini sudah habis")
		}

		tiket := &model.Tiket{
			LayananID: layananID,
			UserID:    userID,
			Tanggal:   tanggal,
			Nomor:     nomor,
			Kode:      fmt.Sprintf("A-%03d", nomor),
			Status:    model.StatusMenunggu,
		}
		if err := repo.Insert(ctx, tx, tiket); err != nil {
			return err
		}

		return outbox.Insert(ctx, tx, model.EventTiketDiambil, model.TiketEvent{
			TiketID:    tiket.ID,
			LayananID:  layananID,
			UserID:     userID,
			StatusBaru: model.StatusMenunggu,
			Waktu:      time.Now(),
		})
	})
}

func bacaNomor(t *testing.T, pool *pgxpool.Pool, layananID int64, tanggal time.Time) []int {
	t.Helper()
	rows, err := pool.Query(konteks(t), `
		SELECT nomor FROM tiket
		WHERE layanan_id = $1 AND tanggal = $2::date
		ORDER BY nomor`, layananID, tanggal)
	if err != nil {
		t.Fatalf("baca nomor: %v", err)
	}
	defer rows.Close()

	var nomor []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			t.Fatalf("scan nomor: %v", err)
		}
		nomor = append(nomor, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterasi nomor: %v", err)
	}
	return nomor
}

func hitung(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(konteks(t), query, args...).Scan(&n); err != nil {
		t.Fatalf("hitung: %v", err)
	}
	return n
}

// ===================== Skenario 1: 50 orang ambil nomor bersamaan =====================

func TestKonkurensi_AmbilNomor50(t *testing.T) {
	pool := tiketDB(t)
	ctx := konteks(t)
	layananID, users := siapkanData(t, pool, 50, nil)
	tanggal := helper.HariIni()

	repo := repository.NewTiketRepository(pool)
	outbox := repository.NewOutboxRepository(pool)
	mgr := repository.NewTxManager(pool)

	var wg sync.WaitGroup
	errs := make(chan error, len(users))
	for _, userID := range users {
		wg.Add(1)
		go func(userID int64) {
			defer wg.Done()
			errs <- ambilNomorUji(ctx, mgr, repo, outbox, layananID, userID, tanggal, nil)
		}(userID)
	}
	wg.Wait()
	close(errs)

	for err := range errs {
		if err != nil {
			t.Errorf("ambil nomor gagal: %v", err)
		}
	}

	nomor := bacaNomor(t, pool, layananID, tanggal)
	if len(nomor) != 50 {
		t.Fatalf("jumlah tiket = %d, mau 50", len(nomor))
	}
	for i, n := range nomor {
		if n != i+1 {
			t.Fatalf("nomor tidak berurutan: posisi %d = %d, mau %d", i, n, i+1)
		}
	}

	event := hitung(t, pool, `SELECT count(*) FROM outbox WHERE event_type = $1`, model.EventTiketDiambil)
	if event != 50 {
		t.Errorf("event outbox = %d, mau 50", event)
	}
}

// ===================== Skenario 2: kuota 10, 30 orang bersamaan =====================

func TestKonkurensi_KuotaHabis(t *testing.T) {
	pool := tiketDB(t)
	ctx := konteks(t)
	kuota := 10
	layananID, users := siapkanData(t, pool, 30, &kuota)
	tanggal := helper.HariIni()

	repo := repository.NewTiketRepository(pool)
	outbox := repository.NewOutboxRepository(pool)
	mgr := repository.NewTxManager(pool)

	var mu sync.Mutex
	sukses, habis := 0, 0
	var wg sync.WaitGroup
	for _, userID := range users {
		wg.Add(1)
		go func(userID int64) {
			defer wg.Done()
			err := ambilNomorUji(ctx, mgr, repo, outbox, layananID, userID, tanggal, &kuota)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				sukses++
			case helper.AsAppError(err) != nil && helper.AsAppError(err).Code == "KUOTA_HABIS":
				habis++
			default:
				t.Errorf("error tak terduga: %v", err)
			}
		}(userID)
	}
	wg.Wait()

	if sukses != 10 {
		t.Errorf("tiket berhasil = %d, mau 10", sukses)
	}
	if habis != 20 {
		t.Errorf("KUOTA_HABIS = %d, mau 20", habis)
	}

	nomor := bacaNomor(t, pool, layananID, tanggal)
	if len(nomor) != 10 {
		t.Fatalf("jumlah tiket = %d, mau 10 (rollback tidak boleh menyisakan tiket)", len(nomor))
	}
	if nomor[0] != 1 || nomor[len(nomor)-1] != 10 {
		t.Errorf("rentang nomor = %d..%d, mau 1..10", nomor[0], nomor[len(nomor)-1])
	}

	event := hitung(t, pool, `SELECT count(*) FROM outbox WHERE event_type = $1`, model.EventTiketDiambil)
	if event != 10 {
		t.Errorf("event outbox = %d, mau 10", event)
	}
}

// ===================== Skenario 3: user sama ambil 2x bersamaan =====================

func TestKonkurensi_UserSamaDuaKali(t *testing.T) {
	pool := tiketDB(t)
	ctx := konteks(t)
	layananID, users := siapkanData(t, pool, 1, nil)
	userID := users[0]
	tanggal := helper.HariIni()

	repo := repository.NewTiketRepository(pool)
	outbox := repository.NewOutboxRepository(pool)
	mgr := repository.NewTxManager(pool)

	var mu sync.Mutex
	sukses := 0
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := ambilNomorUji(ctx, mgr, repo, outbox, layananID, userID, tanggal, nil)
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				sukses++
			}
		}()
	}
	wg.Wait()

	if sukses != 1 {
		t.Fatalf("tiket berhasil = %d, mau tepat 1", sukses)
	}

	aktif := hitung(t, pool, `
		SELECT count(*) FROM tiket
		WHERE user_id = $1 AND status IN ('menunggu', 'dipanggil')`, userID)
	if aktif != 1 {
		t.Errorf("tiket aktif = %d, mau 1", aktif)
	}
}

// ===================== Skenario 4: dua loket memanggil bersamaan =====================

func TestKonkurensi_DuaLoketMemanggil(t *testing.T) {
	pool := tiketDB(t)
	ctx := konteks(t)
	layananID, users := siapkanData(t, pool, 10, nil)
	tanggal := helper.HariIni()

	repo := repository.NewTiketRepository(pool)
	outbox := repository.NewOutboxRepository(pool)
	mgr := repository.NewTxManager(pool)

	for _, userID := range users {
		if err := ambilNomorUji(ctx, mgr, repo, outbox, layananID, userID, tanggal, nil); err != nil {
			t.Fatalf("seed tiket: %v", err)
		}
	}

	loketIDs := []int64{
		tambahLoket(t, pool, layananID, "Loket 1"),
		tambahLoket(t, pool, layananID, "Loket 2"),
	}

	const total = 10
	var mu sync.Mutex
	dipanggil := make([]int64, 0, total)
	batas := time.Now().Add(5 * time.Second)

	var wg sync.WaitGroup
	for _, loketID := range loketIDs {
		wg.Add(1)
		go func(loketID int64) {
			defer wg.Done()
			for {
				mu.Lock()
				cukup := len(dipanggil) >= total
				mu.Unlock()
				if cukup {
					return
				}
				if time.Now().After(batas) {
					t.Errorf("loket %d: melewati batas waktu", loketID)
					return
				}

				var id int64
				err := mgr.WithTx(ctx, func(tx pgx.Tx) error {
					tiket, err := repo.PanggilBerikutnya(ctx, tx, layananID, loketID, tanggal)
					if err != nil {
						return err
					}
					id = tiket.ID
					return outbox.Insert(ctx, tx, model.EventTiketDipanggil, model.TiketEvent{
						TiketID:    tiket.ID,
						LayananID:  layananID,
						UserID:     tiket.UserID,
						LoketID:    &loketID,
						StatusLama: model.StatusMenunggu,
						StatusBaru: model.StatusDipanggil,
						Waktu:      time.Now(),
					})
				})
				if errors.Is(err, pgx.ErrNoRows) {
					// Baris tersisa mungkin sedang di-lock loket lain; tunggu sebentar.
					time.Sleep(2 * time.Millisecond)
					continue
				}
				if err != nil {
					t.Errorf("loket %d: panggil gagal: %v", loketID, err)
					return
				}

				mu.Lock()
				dipanggil = append(dipanggil, id)
				mu.Unlock()
			}
		}(loketID)
	}
	wg.Wait()

	if len(dipanggil) != total {
		t.Fatalf("tiket dipanggil = %d, mau %d", len(dipanggil), total)
	}
	sort.Slice(dipanggil, func(i, j int) bool { return dipanggil[i] < dipanggil[j] })
	for i := 1; i < len(dipanggil); i++ {
		if dipanggil[i] == dipanggil[i-1] {
			t.Fatalf("tiket %d dipanggil dua kali", dipanggil[i])
		}
	}

	jumlahDipanggil := hitung(t, pool, `
		SELECT count(*) FROM tiket
		WHERE layanan_id = $1 AND tanggal = $2::date AND status = 'dipanggil'`, layananID, tanggal)
	if jumlahDipanggil != total {
		t.Errorf("tiket berstatus dipanggil = %d, mau %d", jumlahDipanggil, total)
	}
}
