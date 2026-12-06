package service

import (
	"errors"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/app/repository"
	"github.com/GodzGit/Antri.in/helper"
)

// LoketService berisi logika bisnis sekaligus handler Fiber untuk loket.
type LoketService struct {
	repo *repository.LoketRepository
}

func NewLoketService(repo *repository.LoketRepository) *LoketService {
	return &LoketService{repo: repo}
}

// List menangani GET /api/loket
//
// @Summary      Daftar loket
// @Tags         loket
// @Produce      json
// @Success      200  {object}  model.WebResponse{data=[]model.Loket}
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Bukan admin"
// @Security     BearerAuth
// @Router       /loket [get]
func (s *LoketService) List(c *fiber.Ctx) error {
	list, err := s.repo.List(c.UserContext())
	if err != nil {
		return err
	}

	return helper.Success(c, "daftar loket", list)
}

// Get menangani GET /api/loket/:id
//
// @Summary      Detail loket
// @Tags         loket
// @Produce      json
// @Param        id   path      int  true  "ID loket"
// @Success      200  {object}  model.WebResponse{data=model.Loket}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Bukan admin"
// @Failure      404  {object}  model.ErrorResponse  "Loket tidak ditemukan"
// @Security     BearerAuth
// @Router       /loket/{id} [get]
func (s *LoketService) Get(c *fiber.Ctx) error {
	ctx := c.UserContext()

	id, err := parseID(c)
	if err != nil {
		return err
	}

	loket, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return mapLoketError(err)
	}

	return helper.Success(c, "detail loket", loket)
}

// Create menangani POST /api/loket
//
// @Summary      Buat loket baru
// @Description  Khusus admin (permission loket:manage).
// @Tags         loket
// @Accept       json
// @Produce      json
// @Param        body  body      model.CreateLoketRequest  true  "Data loket"
// @Success      201   {object}  model.WebResponse{data=model.Loket}
// @Failure      400   {object}  model.ErrorResponse  "Body tidak valid atau layanan tidak ditemukan"
// @Failure      401   {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403   {object}  model.ErrorResponse  "Bukan admin"
// @Security     BearerAuth
// @Router       /loket [post]
func (s *LoketService) Create(c *fiber.Ctx) error {
	ctx := c.UserContext()

	var req model.CreateLoketRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body request tidak valid")
	}
	if err := helper.ValidateStruct(&req); err != nil {
		return err
	}

	loket := &model.Loket{
		LayananID: req.LayananID,
		Nama:      req.Nama,
	}

	if err := s.repo.Create(ctx, loket); err != nil {
		return mapLoketError(err)
	}

	return helper.Created(c, "loket berhasil dibuat", loket)
}

// Update menangani PUT /api/loket/:id (termasuk set petugas).
//
// @Summary      Ubah loket
// @Description  Khusus admin (permission loket:manage). petugas_id nullable.
// @Tags         loket
// @Accept       json
// @Produce      json
// @Param        id    path      int                       true  "ID loket"
// @Param        body  body      model.UpdateLoketRequest  true  "Data loket"
// @Success      200   {object}  model.WebResponse{data=model.Loket}
// @Failure      400   {object}  model.ErrorResponse  "Body tidak valid, layanan/petugas tidak ditemukan, atau status loket tidak valid"
// @Failure      401   {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403   {object}  model.ErrorResponse  "Bukan admin"
// @Failure      404   {object}  model.ErrorResponse  "Loket tidak ditemukan"
// @Security     BearerAuth
// @Router       /loket/{id} [put]
func (s *LoketService) Update(c *fiber.Ctx) error {
	ctx := c.UserContext()

	id, err := parseID(c)
	if err != nil {
		return err
	}

	var req model.UpdateLoketRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("body request tidak valid")
	}
	if err := helper.ValidateStruct(&req); err != nil {
		return err
	}

	loket := &model.Loket{
		ID:        id,
		LayananID: req.LayananID,
		Nama:      req.Nama,
		PetugasID: req.PetugasID,
	}

	if err := s.repo.Update(ctx, loket); err != nil {
		return mapLoketError(err)
	}

	// Ambil ulang supaya response berisi data lengkap (nama layanan/petugas).
	lengkap, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return mapLoketError(err)
	}

	return helper.Success(c, "loket berhasil diperbarui", lengkap)
}

// Delete menangani DELETE /api/loket/:id
//
// @Summary      Hapus loket
// @Description  Khusus admin (permission loket:manage).
// @Tags         loket
// @Produce      json
// @Param        id   path      int  true  "ID loket"
// @Success      200  {object}  model.WebResponse{data=object{id=int}}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Bukan admin"
// @Failure      404  {object}  model.ErrorResponse  "Loket tidak ditemukan"
// @Security     BearerAuth
// @Router       /loket/{id} [delete]
func (s *LoketService) Delete(c *fiber.Ctx) error {
	ctx := c.UserContext()

	id, err := parseID(c)
	if err != nil {
		return err
	}

	if err := s.repo.Delete(ctx, id); err != nil {
		return mapLoketError(err)
	}

	return helper.Success(c, "loket berhasil dihapus", fiber.Map{"id": id})
}

// Buka menangani PATCH /api/loket/:id/buka
//
// @Summary      Buka loket
// @Description  Admin bebas; petugas hanya boleh membuka loket yang ditugaskan padanya. Loket tanpa petugas hanya boleh dibuka admin.
// @Tags         loket
// @Produce      json
// @Param        id   path      int  true  "ID loket"
// @Success      200  {object}  model.WebResponse{data=model.Loket}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Bukan petugas loket ini"
// @Failure      404  {object}  model.ErrorResponse  "Loket tidak ditemukan"
// @Failure      409  {object}  model.ErrorResponse  "Status loket sudah buka"
// @Security     BearerAuth
// @Router       /loket/{id}/buka [patch]
func (s *LoketService) Buka(c *fiber.Ctx) error {
	return s.setStatus(c, model.LoketBuka)
}

// Tutup menangani PATCH /api/loket/:id/tutup
//
// @Summary      Tutup loket
// @Description  Admin bebas; petugas hanya boleh menutup loket yang ditugaskan padanya. Loket tanpa petugas hanya boleh ditutup admin.
// @Tags         loket
// @Produce      json
// @Param        id   path      int  true  "ID loket"
// @Success      200  {object}  model.WebResponse{data=model.Loket}
// @Failure      400  {object}  model.ErrorResponse  "ID tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Bukan petugas loket ini"
// @Failure      404  {object}  model.ErrorResponse  "Loket tidak ditemukan"
// @Failure      409  {object}  model.ErrorResponse  "Status loket sudah tutup"
// @Security     BearerAuth
// @Router       /loket/{id}/tutup [patch]
func (s *LoketService) Tutup(c *fiber.Ctx) error {
	return s.setStatus(c, model.LoketTutup)
}

// setStatus membuka/menutup loket sekaligus mengecek siapa yang berhak.
func (s *LoketService) setStatus(c *fiber.Ctx, status string) error {
	ctx := c.UserContext()

	id, err := parseID(c)
	if err != nil {
		return err
	}

	loket, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return mapLoketError(err)
	}
	if loket.Status == status {
		return helper.Conflict("status loket sudah " + status)
	}

	// Hanya admin atau petugas yang ditugaskan di loket ini yang boleh.
	if err := pastikanPetugasLoket(currentRole(c), loket.PetugasID, currentUserID(c)); err != nil {
		return err
	}

	if err := s.repo.SetStatus(ctx, id, status); err != nil {
		return mapLoketError(err)
	}

	lengkap, err := s.repo.GetByID(ctx, id)
	if err != nil {
		return mapLoketError(err)
	}

	return helper.Success(c, "status loket sekarang "+status, lengkap)
}

// mapLoketError menerjemahkan error database menjadi AppError yang rapi.
func mapLoketError(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return helper.NotFound("loket tidak ditemukan")
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23503": // foreign key: layanan_id / petugas_id tidak ada
			return helper.BadRequest("layanan atau petugas tidak ditemukan")
		case "23514": // check constraint: status tidak valid
			return helper.BadRequest("status loket tidak valid")
		}
	}

	return err
}
