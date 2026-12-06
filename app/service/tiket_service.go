package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/app/repository"
	"github.com/GodzGit/Antri.in/helper"
)

// TiketStore adalah bagian repository tiket yang dipakai service.
// Dibuat sebagai interface supaya service bisa diuji dengan mock.
type TiketStore interface {
	CekTiketAktif(ctx context.Context, db repository.DBTX, userID, layananID int64, tanggal time.Time) (bool, error)
	AmbilNomor(ctx context.Context, db repository.DBTX, layananID int64, tanggal time.Time) (int, error)
	Insert(ctx context.Context, db repository.DBTX, t *model.Tiket) error
	GetByID(ctx context.Context, id int64) (*model.Tiket, error)
	ListByUser(ctx context.Context, userID int64) ([]model.TiketSaya, error)
	Posisi(ctx context.Context, layananID int64, tanggal time.Time, nomor int) (int, error)
	Papan(ctx context.Context, layananID int64, tanggal time.Time) (*model.PapanAntrean, error)
	PanggilBerikutnya(ctx context.Context, db repository.DBTX, layananID, loketID int64, tanggal time.Time) (*model.Tiket, error)
	UbahStatus(ctx context.Context, db repository.DBTX, id int64, dari, ke string) (bool, error)
	PanggilUlang(ctx context.Context, db repository.DBTX, id int64, loketID *int64) (bool, error)
	Batal(ctx context.Context, db repository.DBTX, id, userID int64) (bool, error)
	GetLoketInfo(ctx context.Context, loketID int64) (*model.LoketInfo, error)
}

// LayananReader adalah bagian repository layanan yang dibutuhkan tiket service.
type LayananReader interface {
	GetByID(ctx context.Context, id int64) (*model.Layanan, error)
}

// OutboxWriter mencatat event ke tabel outbox.
type OutboxWriter interface {
	Insert(ctx context.Context, db repository.DBTX, eventType string, payload any) error
}

// TxRunner menjalankan fungsi di dalam satu transaksi database.
type TxRunner interface {
	WithTx(ctx context.Context, fn func(tx pgx.Tx) error) error
}

// TiketService berisi logika bisnis sekaligus handler Fiber untuk tiket.
// Setiap perubahan status tiket WAJIB menulis event outbox di transaksi yang sama.
type TiketService struct {
	tiketRepo   TiketStore
	layananRepo LayananReader
	outboxRepo  OutboxWriter
	txManager   TxRunner
}

func NewTiketService(
	tiketRepo TiketStore,
	layananRepo LayananReader,
	outboxRepo OutboxWriter,
	txManager TxRunner,
) *TiketService {
	return &TiketService{
		tiketRepo:   tiketRepo,
		layananRepo: layananRepo,
		outboxRepo:  outboxRepo,
		txManager:   txManager,
	}
}

// AmbilNomor menangani POST /api/layanan/:id/tiket
// Seluruh proses berjalan dalam satu transaksi:
// cek layanan & tiket aktif -> naikkan nomor harian -> cek kuota -> insert tiket -> outbox.
//
// @Summary      Ambil nomor antrean
// @Description  Nomor unik per layanan per hari (WIB). Satu pengguna hanya boleh punya satu tiket aktif per layanan per hari. Ditolak di luar jam operasional layanan.
// @Tags         tiket
// @Produce      json
// @Param        id   path      int  true  "ID layanan"
// @Success      201  {object}  model.WebResponse{data=model.Tiket}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid atau layanan sedang tidak aktif"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      404  {object}  model.ErrorResponse  "Layanan tidak ditemukan"
// @Failure      409  {object}  model.ErrorResponse  "Tiket aktif ganda, kuota habis (KUOTA_HABIS), atau layanan tutup (LAYANAN_TUTUP)"
// @Security     BearerAuth
// @Router       /layanan/{id}/tiket [post]
func (s *TiketService) AmbilNomor(c *fiber.Ctx) error {
	ctx := c.UserContext()

	layananID, err := parseID(c)
	if err != nil {
		return err
	}

	userID := currentUserID(c)
	if userID <= 0 {
		return helper.Unauthorized("silakan login terlebih dahulu")
	}

	layanan, err := s.layananRepo.GetByID(ctx, layananID)
	if err != nil {
		return mapLayananError(err)
	}
	if !layanan.IsActive {
		return helper.BadRequest("layanan sedang tidak aktif")
	}
	if layanan.JamBuka != nil && layanan.JamTutup != nil &&
		!dalamJamOperasional(helper.Sekarang(), *layanan.JamBuka, *layanan.JamTutup) {
		return helper.NewError(409, "LAYANAN_TUTUP",
			fmt.Sprintf("Layanan buka pukul %s–%s", *layanan.JamBuka, *layanan.JamTutup))
	}

	tanggal := helper.HariIni()
	tiket := &model.Tiket{
		LayananID: layananID,
		UserID:    userID,
		Tanggal:   tanggal,
		Status:    model.StatusMenunggu,
	}

	err = s.txManager.WithTx(ctx, func(tx pgx.Tx) error {
		// 1. Satu user hanya boleh punya satu tiket aktif per layanan per hari.
		aktif, err := s.tiketRepo.CekTiketAktif(ctx, tx, userID, layananID, tanggal)
		if err != nil {
			return err
		}
		if aktif {
			return helper.Conflict("kamu masih punya tiket aktif untuk layanan ini")
		}

		// 2. Naikkan nomor harian secara atomik.
		nomor, err := s.tiketRepo.AmbilNomor(ctx, tx, layananID, tanggal)
		if err != nil {
			return err
		}

		// 3. Cek kuota. Error di sini membuat transaksi rollback,
		//    sehingga nomor yang sudah naik tidak terpakai.
		if layanan.KuotaHarian != nil && nomor > *layanan.KuotaHarian {
			return helper.NewError(409, "KUOTA_HABIS", "Kuota layanan hari ini sudah habis")
		}

		// 4. Simpan tiket.
		tiket.Nomor = nomor
		tiket.Kode = fmt.Sprintf("%s-%03d", layanan.Kode, nomor)
		if err := s.tiketRepo.Insert(ctx, tx, tiket); err != nil {
			return err
		}

		// 5. Catat event outbox di transaksi yang sama.
		return s.outboxRepo.Insert(ctx, tx, model.EventTiketDiambil,
			newTiketEvent(tiket, "", model.StatusMenunggu))
	})
	if err != nil {
		return mapTiketError(err)
	}

	return helper.Created(c, "tiket berhasil diambil", tiket)
}

// Saya menangani GET /api/tiket/saya
//
// @Summary      Daftar tiket milik pengguna yang login
// @Tags         tiket
// @Produce      json
// @Success      200  {object}  model.WebResponse{data=[]model.TiketSaya}
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Security     BearerAuth
// @Router       /tiket/saya [get]
func (s *TiketService) Saya(c *fiber.Ctx) error {
	ctx := c.UserContext()

	userID := currentUserID(c)
	if userID <= 0 {
		return helper.Unauthorized("silakan login terlebih dahulu")
	}

	list, err := s.tiketRepo.ListByUser(ctx, userID)
	if err != nil {
		return err
	}

	return helper.Success(c, "daftar tiket saya", list)
}

// Detail menangani GET /api/tiket/:id (termasuk posisi di antrean).
//
// @Summary      Detail tiket
// @Description  Pengunjung hanya boleh melihat tiket miliknya; admin/petugas boleh melihat semua tiket.
// @Tags         tiket
// @Produce      json
// @Param        id   path      int  true  "ID tiket"
// @Success      200  {object}  model.WebResponse{data=object{tiket=model.Tiket,posisi=int}}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Tiket ini bukan milik pengguna"
// @Failure      404  {object}  model.ErrorResponse  "Tiket tidak ditemukan"
// @Security     BearerAuth
// @Router       /tiket/{id} [get]
func (s *TiketService) Detail(c *fiber.Ctx) error {
	ctx := c.UserContext()

	id, err := parseID(c)
	if err != nil {
		return err
	}

	tiket, err := s.tiketRepo.GetByID(ctx, id)
	if err != nil {
		return mapTiketError(err)
	}

	// Pengunjung hanya boleh melihat tiketnya sendiri; admin/petugas boleh semua.
	role := currentRole(c)
	if role != "admin" && role != "petugas" && tiket.UserID != currentUserID(c) {
		return helper.Forbidden("tiket ini bukan milik kamu")
	}

	posisi := 0
	if tiket.Status == model.StatusMenunggu {
		posisi, err = s.tiketRepo.Posisi(ctx, tiket.LayananID, tiket.Tanggal, tiket.Nomor)
		if err != nil {
			return err
		}
	}

	return helper.Success(c, "detail tiket", fiber.Map{
		"tiket":  tiket,
		"posisi": posisi,
	})
}

// Batal menangani DELETE /api/tiket/:id (hanya tiket berstatus menunggu).
//
// @Summary      Batalkan tiket
// @Description  Hanya tiket milik pengguna yang login dan masih berstatus menunggu.
// @Tags         tiket
// @Produce      json
// @Param        id   path      int  true  "ID tiket"
// @Success      200  {object}  model.WebResponse{data=object{id=int}}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Tiket ini bukan milik pengguna"
// @Failure      404  {object}  model.ErrorResponse  "Tiket tidak ditemukan"
// @Failure      409  {object}  model.ErrorResponse  "Tiket tidak berstatus menunggu atau sudah berubah"
// @Security     BearerAuth
// @Router       /tiket/{id} [delete]
func (s *TiketService) Batal(c *fiber.Ctx) error {
	ctx := c.UserContext()

	id, err := parseID(c)
	if err != nil {
		return err
	}

	userID := currentUserID(c)
	if userID <= 0 {
		return helper.Unauthorized("silakan login terlebih dahulu")
	}

	tiket, err := s.tiketRepo.GetByID(ctx, id)
	if err != nil {
		return mapTiketError(err)
	}
	if tiket.UserID != userID {
		return helper.Forbidden("tiket ini bukan milik kamu")
	}
	if tiket.Status != model.StatusMenunggu {
		return helper.Conflict("tiket hanya bisa dibatalkan saat masih menunggu")
	}

	err = s.txManager.WithTx(ctx, func(tx pgx.Tx) error {
		ok, err := s.tiketRepo.Batal(ctx, tx, id, userID)
		if err != nil {
			return err
		}
		if !ok {
			return helper.Conflict("tiket tidak bisa dibatalkan lagi")
		}
		return s.outboxRepo.Insert(ctx, tx, model.EventTiketDibatalkan,
			newTiketEvent(tiket, model.StatusMenunggu, model.StatusBatal))
	})
	if err != nil {
		return mapTiketError(err)
	}

	return helper.Success(c, "tiket berhasil dibatalkan", fiber.Map{"id": id})
}

// Papan menangani GET /api/layanan/:id/antrean
//
// @Summary      Papan antrean layanan
// @Description  Berisi tiket yang sedang dipanggil dan yang masih menunggu pada hari ini (WIB).
// @Tags         tiket
// @Produce      json
// @Param        id   path      int  true  "ID layanan"
// @Success      200  {object}  model.WebResponse{data=model.PapanAntrean}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Security     BearerAuth
// @Router       /layanan/{id}/antrean [get]
func (s *TiketService) Papan(c *fiber.Ctx) error {
	ctx := c.UserContext()

	layananID, err := parseID(c)
	if err != nil {
		return err
	}

	papan, err := s.tiketRepo.Papan(ctx, layananID, helper.HariIni())
	if err != nil {
		return err
	}

	return helper.Success(c, "papan antrean", papan)
}

// Panggil menangani POST /api/loket/:id/panggil
//
// @Summary      Panggil antrean berikutnya
// @Description  Admin bebas; petugas hanya boleh memanggil di loket yang ditugaskan padanya. Loket tanpa petugas hanya boleh dioperasikan admin.
// @Tags         tiket
// @Produce      json
// @Param        id   path      int  true  "ID loket"
// @Success      200  {object}  model.WebResponse{data=model.Tiket}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Bukan petugas loket ini"
// @Failure      404  {object}  model.ErrorResponse  "Loket tidak ditemukan atau tidak ada antrean yang menunggu"
// @Failure      409  {object}  model.ErrorResponse  "Loket sedang tutup"
// @Security     BearerAuth
// @Router       /loket/{id}/panggil [post]
func (s *TiketService) Panggil(c *fiber.Ctx) error {
	ctx := c.UserContext()

	loketID, err := parseID(c)
	if err != nil {
		return err
	}

	loket, err := s.tiketRepo.GetLoketInfo(ctx, loketID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.NotFound("loket tidak ditemukan")
		}
		return err
	}
	if err := pastikanPetugasLoket(currentRole(c), loket.PetugasID, currentUserID(c)); err != nil {
		return err
	}
	if loket.Status != "buka" {
		return helper.Conflict("loket sedang tutup")
	}

	tanggal := helper.HariIni()
	var tiket *model.Tiket

	err = s.txManager.WithTx(ctx, func(tx pgx.Tx) error {
		t, err := s.tiketRepo.PanggilBerikutnya(ctx, tx, loket.LayananID, loketID, tanggal)
		if errors.Is(err, pgx.ErrNoRows) {
			return helper.NotFound("tidak ada antrean yang menunggu")
		}
		if err != nil {
			return err
		}
		tiket = t

		return s.outboxRepo.Insert(ctx, tx, model.EventTiketDipanggil,
			newTiketEvent(tiket, model.StatusMenunggu, model.StatusDipanggil))
	})
	if err != nil {
		return mapTiketError(err)
	}

	return helper.Success(c, "tiket dipanggil", tiket)
}

// Selesai menangani POST /api/tiket/:id/selesai (dipanggil -> selesai).
//
// @Summary      Selesaikan tiket
// @Description  Admin bebas; petugas hanya boleh menyelesaikan tiket di loket yang ditugaskan padanya.
// @Tags         tiket
// @Produce      json
// @Param        id   path      int  true  "ID tiket"
// @Success      200  {object}  model.WebResponse{data=model.Tiket}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Bukan petugas loket ini"
// @Failure      404  {object}  model.ErrorResponse  "Tiket atau loket tidak ditemukan"
// @Failure      409  {object}  model.ErrorResponse  "Status tiket bukan dipanggil atau sudah berubah"
// @Security     BearerAuth
// @Router       /tiket/{id}/selesai [post]
func (s *TiketService) Selesai(c *fiber.Ctx) error {
	return s.ubahStatus(c, model.StatusDipanggil, model.StatusSelesai, model.EventTiketSelesai)
}

// Lewati menangani POST /api/tiket/:id/lewati (dipanggil -> dilewati).
//
// @Summary      Lewati tiket
// @Description  Admin bebas; petugas hanya boleh melewati tiket di loket yang ditugaskan padanya.
// @Tags         tiket
// @Produce      json
// @Param        id   path      int  true  "ID tiket"
// @Success      200  {object}  model.WebResponse{data=model.Tiket}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Bukan petugas loket ini"
// @Failure      404  {object}  model.ErrorResponse  "Tiket atau loket tidak ditemukan"
// @Failure      409  {object}  model.ErrorResponse  "Status tiket bukan dipanggil atau sudah berubah"
// @Security     BearerAuth
// @Router       /tiket/{id}/lewati [post]
func (s *TiketService) Lewati(c *fiber.Ctx) error {
	return s.ubahStatus(c, model.StatusDipanggil, model.StatusDilewati, model.EventTiketDilewati)
}

// PanggilUlang menangani POST /api/tiket/:id/panggil-ulang
// (dipanggil/dilewati -> dipanggil).
//
// @Summary      Panggil ulang tiket
// @Description  Admin bebas; petugas hanya boleh memanggil ulang tiket di loket yang ditugaskan padanya.
// @Tags         tiket
// @Produce      json
// @Param        id   path      int  true  "ID tiket"
// @Success      200  {object}  model.WebResponse{data=model.Tiket}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Bukan petugas loket ini"
// @Failure      404  {object}  model.ErrorResponse  "Tiket atau loket tidak ditemukan"
// @Failure      409  {object}  model.ErrorResponse  "Status tiket bukan dipanggil/dilewati atau sudah berubah"
// @Security     BearerAuth
// @Router       /tiket/{id}/panggil-ulang [post]
func (s *TiketService) PanggilUlang(c *fiber.Ctx) error {
	ctx := c.UserContext()

	id, err := parseID(c)
	if err != nil {
		return err
	}

	tiket, err := s.tiketRepo.GetByID(ctx, id)
	if err != nil {
		return mapTiketError(err)
	}
	if err := s.pastikanLoketTiket(c, tiket); err != nil {
		return err
	}
	if tiket.Status != model.StatusDipanggil && tiket.Status != model.StatusDilewati {
		return helper.Conflict("hanya tiket yang dipanggil/dilewati bisa dipanggil ulang")
	}

	statusLama := tiket.Status
	err = s.txManager.WithTx(ctx, func(tx pgx.Tx) error {
		ok, err := s.tiketRepo.PanggilUlang(ctx, tx, id, tiket.LoketID)
		if err != nil {
			return err
		}
		if !ok {
			return helper.Conflict("tiket tidak bisa dipanggil ulang")
		}

		return s.outboxRepo.Insert(ctx, tx, model.EventTiketDipanggil,
			newTiketEvent(tiket, statusLama, model.StatusDipanggil))
	})
	if err != nil {
		return mapTiketError(err)
	}

	tiket.Status = model.StatusDipanggil
	return helper.Success(c, "tiket dipanggil ulang", tiket)
}

// ubahStatus adalah pola umum untuk aksi petugas: cek transisi lalu update + outbox.
func (s *TiketService) ubahStatus(c *fiber.Ctx, dari, ke, event string) error {
	ctx := c.UserContext()

	id, err := parseID(c)
	if err != nil {
		return err
	}

	tiket, err := s.tiketRepo.GetByID(ctx, id)
	if err != nil {
		return mapTiketError(err)
	}
	if err := s.pastikanLoketTiket(c, tiket); err != nil {
		return err
	}
	if tiket.Status != dari {
		return helper.Conflict(fmt.Sprintf("status tiket harus %q, sekarang %q", dari, tiket.Status))
	}

	err = s.txManager.WithTx(ctx, func(tx pgx.Tx) error {
		ok, err := s.tiketRepo.UbahStatus(ctx, tx, id, dari, ke)
		if err != nil {
			return err
		}
		if !ok {
			return helper.Conflict("status tiket sudah berubah, coba lagi")
		}

		return s.outboxRepo.Insert(ctx, tx, event, newTiketEvent(tiket, dari, ke))
	})
	if err != nil {
		return mapTiketError(err)
	}

	tiket.Status = ke
	return helper.Success(c, "status tiket diperbarui", tiket)
}

// pastikanPetugasLoket: admin bebas, petugas hanya loket yang ditugaskan padanya.
// Loket tanpa petugas hanya boleh dioperasikan admin.
func pastikanPetugasLoket(role string, petugasID *int64, userID int64) error {
	if role == "admin" {
		return nil
	}
	if petugasID != nil && *petugasID == userID {
		return nil
	}
	return helper.Forbidden("kamu bukan petugas loket ini")
}

// pastikanLoketTiket mengecek otorisasi lewat loket tempat tiket dipanggil.
func (s *TiketService) pastikanLoketTiket(c *fiber.Ctx, tiket *model.Tiket) error {
	if tiket.LoketID == nil {
		return pastikanPetugasLoket(currentRole(c), nil, currentUserID(c))
	}
	loket, err := s.tiketRepo.GetLoketInfo(c.UserContext(), *tiket.LoketID)
	if errors.Is(err, pgx.ErrNoRows) {
		return helper.NotFound("loket tidak ditemukan")
	}
	if err != nil {
		return err
	}
	return pastikanPetugasLoket(currentRole(c), loket.PetugasID, currentUserID(c))
}

// dalamJamOperasional mengecek jam sekarang (WIB) terhadap jam buka–tutup "HH:MM".
// Buka inklusif, tutup eksklusif. Jam tidak valid dianggap buka agar layanan tak terkunci.
func dalamJamOperasional(now time.Time, buka, tutup string) bool {
	b, err := time.Parse("15:04", buka)
	if err != nil {
		return true
	}
	t, err := time.Parse("15:04", tutup)
	if err != nil {
		return true
	}
	jam := now.In(helper.WIB)
	menit := jam.Hour()*60 + jam.Minute()
	return menit >= b.Hour()*60+b.Minute() && menit < t.Hour()*60+t.Minute()
}

// newTiketEvent menyusun payload outbox untuk perubahan status tiket.
func newTiketEvent(t *model.Tiket, lama, baru string) model.TiketEvent {
	return model.TiketEvent{
		TiketID:    t.ID,
		LayananID:  t.LayananID,
		UserID:     t.UserID,
		LoketID:    t.LoketID,
		StatusLama: lama,
		StatusBaru: baru,
		Waktu:      time.Now(),
	}
}

// mapTiketError menerjemahkan error database menjadi AppError yang rapi.
func mapTiketError(err error) error {
	if err == nil {
		return nil
	}

	// Error yang sudah berbentuk *AppError diteruskan apa adanya.
	if appErr := helper.AsAppError(err); appErr != nil {
		return appErr
	}

	if errors.Is(err, pgx.ErrNoRows) {
		return helper.NotFound("data tidak ditemukan")
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		if pgErr.ConstraintName == "idx_tiket_aktif_per_user_layanan" {
			return helper.Conflict("kamu masih punya tiket aktif untuk layanan ini")
		}
		return helper.Conflict("terjadi duplikasi data")
	}

	return err
}
