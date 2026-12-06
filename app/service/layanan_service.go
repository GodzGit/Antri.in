package service

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/helper"
)

// LayananStore adalah bagian repository layanan yang dipakai service.
// Dibuat sebagai interface supaya service bisa diuji dengan mock.
type LayananStore interface {
	List(ctx context.Context, hanyaAktif bool) ([]model.Layanan, error)
	GetByID(ctx context.Context, id int64) (*model.Layanan, error)
	Create(ctx context.Context, m *model.Layanan) error
	Update(ctx context.Context, m *model.Layanan) error
	SoftDelete(ctx context.Context, id int64) error
}

// LayananService berisi logika bisnis sekaligus handler Fiber untuk layanan.
// Proyek ini tidak memakai layer controller/handler terpisah.
type LayananService struct {
	repo LayananStore
}

func NewLayananService(repo LayananStore) *LayananService {
	return &LayananService{repo: repo}
}

// List menangani GET /api/layanan
// Query opsional: ?aktif=true untuk hanya menampilkan layanan aktif.
//
// @Summary      Daftar layanan
// @Description  Gunakan query aktif=true untuk hanya menampilkan layanan yang aktif.
// @Tags         layanan
// @Produce      json
// @Param        aktif  query     bool  false  "Hanya layanan aktif"
// @Success      200     {object}  model.WebResponse{data=[]model.Layanan}
// @Failure      401     {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Security     BearerAuth
// @Router       /layanan [get]
func (s *LayananService) List(c *fiber.Ctx) error {
	ctx := c.UserContext()

	hanyaAktif := c.Query("aktif") == "true"

	list, err := s.repo.List(ctx, hanyaAktif)
	if err != nil {
		return err
	}

	return helper.Success(c, "daftar layanan", list)
}

// Get menangani GET /api/layanan/:id
//
// @Summary      Detail layanan
// @Tags         layanan
// @Produce      json
// @Param        id   path      int  true  "ID layanan"
// @Success      200  {object}  model.WebResponse{data=model.Layanan}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      404  {object}  model.ErrorResponse  "Layanan tidak ditemukan"
// @Security     BearerAuth
// @Router       /layanan/{id} [get]
func (s *LayananService) Get(c *fiber.Ctx) error {
	ctx := c.UserContext()

	id, err := parseID(c)
	if err != nil {
		return err
	}

	layanan, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return mapLayananError(err)
	}

	return helper.Success(c, "detail layanan", layanan)
}

// Create menangani POST /api/layanan
//
// @Summary      Buat layanan baru
// @Description  Khusus admin (permission layanan:manage). jam_buka dan jam_tutup wajib berformat HH:MM dengan jam_buka < jam_tutup.
// @Tags         layanan
// @Accept       json
// @Produce      json
// @Param        body  body      model.CreateLayananRequest  true  "Data layanan"
// @Success      201   {object}  model.WebResponse{data=model.Layanan}
// @Failure      400   {object}  model.ErrorResponse  "Body/validasi gagal, format jam salah, atau jam_buka tidak lebih awal dari jam_tutup"
// @Failure      401   {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403   {object}  model.ErrorResponse  "Bukan admin"
// @Failure      409   {object}  model.ErrorResponse  "Kode layanan sudah dipakai"
// @Security     BearerAuth
// @Router       /layanan [post]
func (s *LayananService) Create(c *fiber.Ctx) error {
	ctx := c.UserContext()

	var req model.CreateLayananRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body request tidak valid")
	}
	if err := helper.ValidateStruct(&req); err != nil {
		return err
	}
	if err := validasiJam(req.JamBuka, req.JamTutup); err != nil {
		return err
	}

	layanan := &model.Layanan{
		Kode:            req.Kode,
		Nama:            req.Nama,
		Deskripsi:       optionalString(req.Deskripsi),
		JamBuka:         &req.JamBuka,
		JamTutup:        &req.JamTutup,
		KuotaHarian:     req.KuotaHarian,
		RataDurasiMenit: req.RataDurasiMenit,
		IsActive:        true,
	}

	if err := s.repo.Create(ctx, layanan); err != nil {
		return mapLayananError(err)
	}

	return helper.Created(c, "layanan berhasil dibuat", layanan)
}

// Update menangani PUT /api/layanan/:id
//
// @Summary      Ubah layanan
// @Description  Khusus admin (permission layanan:manage). jam_buka dan jam_tutup wajib berformat HH:MM dengan jam_buka < jam_tutup.
// @Tags         layanan
// @Accept       json
// @Produce      json
// @Param        id    path      int                         true  "ID layanan"
// @Param        body  body      model.UpdateLayananRequest  true  "Data layanan"
// @Success      200   {object}  model.WebResponse{data=model.Layanan}
// @Failure      400   {object}  model.ErrorResponse  "Body/validasi gagal atau format jam salah"
// @Failure      401   {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403   {object}  model.ErrorResponse  "Bukan admin"
// @Failure      404   {object}  model.ErrorResponse  "Layanan tidak ditemukan"
// @Failure      409   {object}  model.ErrorResponse  "Kode layanan sudah dipakai"
// @Security     BearerAuth
// @Router       /layanan/{id} [put]
func (s *LayananService) Update(c *fiber.Ctx) error {
	ctx := c.UserContext()

	id, err := parseID(c)
	if err != nil {
		return err
	}

	var req model.UpdateLayananRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body request tidak valid")
	}
	if err := helper.ValidateStruct(&req); err != nil {
		return err
	}
	if err := validasiJam(req.JamBuka, req.JamTutup); err != nil {
		return err
	}

	layanan := &model.Layanan{
		ID:              id,
		Kode:            req.Kode,
		Nama:            req.Nama,
		Deskripsi:       optionalString(req.Deskripsi),
		JamBuka:         &req.JamBuka,
		JamTutup:        &req.JamTutup,
		KuotaHarian:     req.KuotaHarian,
		RataDurasiMenit: req.RataDurasiMenit,
		IsActive:        req.IsActive,
	}

	if err := s.repo.Update(ctx, layanan); err != nil {
		return mapLayananError(err)
	}

	// Ambil ulang supaya response berisi data lengkap (termasuk created_at).
	lengkap, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return mapLayananError(err)
	}

	return helper.Success(c, "layanan berhasil diperbarui", lengkap)
}

// Delete menangani DELETE /api/layanan/:id (soft delete).
//
// @Summary      Nonaktifkan layanan
// @Description  Khusus admin (permission layanan:manage). Soft delete: layanan tidak dihapus fisik.
// @Tags         layanan
// @Produce      json
// @Param        id   path      int  true  "ID layanan"
// @Success      200  {object}  model.WebResponse{data=object{id=int}}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Bukan admin"
// @Failure      404  {object}  model.ErrorResponse  "Layanan tidak ditemukan"
// @Security     BearerAuth
// @Router       /layanan/{id} [delete]
func (s *LayananService) Delete(c *fiber.Ctx) error {
	ctx := c.UserContext()

	id, err := parseID(c)
	if err != nil {
		return err
	}

	if err := s.repo.SoftDelete(ctx, id); err != nil {
		return mapLayananError(err)
	}

	return helper.Success(c, "layanan berhasil dinonaktifkan", fiber.Map{"id": id})
}

// parseID mengambil :id dari path dan memastikan valid.
func parseID(c *fiber.Ctx) (int64, error) {
	id, err := strconv.ParseInt(c.Params("id"), 10, 64)
	if err != nil || id <= 0 {
		return 0, helper.BadRequest("id tidak valid")
	}
	return id, nil
}

// optionalString mengubah string kosong menjadi nil supaya kolom nullable tetap NULL.
func optionalString(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

// validasiJam memastikan format HH:MM dan jam_buka lebih awal dari jam_tutup.
func validasiJam(buka, tutup string) error {
	b, err := time.Parse("15:04", buka)
	if err != nil || len(buka) != 5 {
		return helper.BadRequest("jam_buka harus berformat HH:MM")
	}
	t, err := time.Parse("15:04", tutup)
	if err != nil || len(tutup) != 5 {
		return helper.BadRequest("jam_tutup harus berformat HH:MM")
	}
	if !b.Before(t) {
		return helper.BadRequest("jam_buka harus lebih awal dari jam_tutup")
	}
	return nil
}

// mapLayananError menerjemahkan error database menjadi AppError yang rapi.
func mapLayananError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return helper.NotFound("layanan tidak ditemukan")
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return helper.Conflict("kode layanan sudah dipakai")
	}

	return err
}
