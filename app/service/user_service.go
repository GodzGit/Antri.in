package service

import (
	"context"
	"errors"
	"strconv"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/app/repository"
	"github.com/GodzGit/Antri.in/helper"
)

// pesanAdminTerakhir dikembalikan (409) ketika perubahan akan menyisakan nol admin aktif.
const pesanAdminTerakhir = "tidak bisa mengubah admin terakhir"

// UserStore adalah bagian repository user yang dipakai AuthService dan UserService di luar transaksi.
// Dibuat sebagai interface supaya service bisa diuji dengan mock.
type UserStore interface {
	FindAll(ctx context.Context, cursorID int64, limit int) ([]model.UserResponse, error)
	FindByEmail(ctx context.Context, email string) (*model.User, error)
	FindByID(ctx context.Context, id int64) (*model.User, error)
	FindDetailByID(ctx context.Context, id int64) (*model.UserResponse, error)
	ExistsByEmail(ctx context.Context, email string) (bool, error)
	Create(ctx context.Context, user *model.User) error
}

// RoleStore adalah bagian repository role yang dipakai AuthService dan UserService.
type RoleStore interface {
	FindByID(ctx context.Context, id int64) (*model.Role, error)
	FindByName(ctx context.Context, nama string) (*model.Role, error)
}

// AccountTxRunner menjalankan fungsi di dalam satu transaksi database dengan akses ke
// operasi user dan refresh token (repository.AccountTx).
type AccountTxRunner interface {
	InTx(ctx context.Context, fn func(repository.AccountTx) error) error
}

// UserService menangani logika bisnis dan HTTP handler Fiber untuk manajemen data user.
// Seluruh endpoint di service ini hanya boleh diakses oleh role admin
// (dilindungi oleh middleware.RequirePermission(model.PermissionUserManage)).
type UserService struct {
	userRepo UserStore
	roleRepo RoleStore
	tx       AccountTxRunner
}

// NewUserService membuat instance baru UserService dengan dependensi repository yang diperlukan.
// tx dipakai untuk perubahan role/status yang harus atomik (perlindungan admin terakhir dan
// pencabutan refresh token).
func NewUserService(
	userRepo UserStore,
	roleRepo RoleStore,
	tx AccountTxRunner,
) *UserService {
	return &UserService{
		userRepo: userRepo,
		roleRepo: roleRepo,
		tx:       tx,
	}
}

// parseCursor membaca query ?cursor=. next_cursor yang dikirim List adalah base64 dari ID
// (helper.EncodeCursor), jadi harus di-decode; angka polos tetap diterima.
// Cursor kosong atau tidak valid berarti mulai dari awal.
func parseCursor(raw string) int64 {
	if raw == "" {
		return 0
	}
	if id := helper.DecodeCursor(raw); id > 0 {
		return id
	}
	if id, err := strconv.ParseInt(raw, 10, 64); err == nil && id > 0 {
		return id
	}
	return 0
}

// List godoc
//
// List mengembalikan daftar seluruh user menggunakan cursor-based pagination.
//
// Query params:
//   - limit  : jumlah data per halaman (default 10, maksimum 100)
//   - cursor : nilai cursor dari respons halaman sebelumnya (base64-encoded ID)
//
// Response: { success, data: []UserResponse, meta: { next_cursor, limit } }
//
// @Summary      Daftar pengguna
// @Description  Khusus admin (permission user:manage). Diurutkan berdasarkan id naik; gunakan meta.next_cursor untuk halaman berikutnya.
// @Tags         users
// @Produce      json
// @Param        limit   query     int     false  "Jumlah per halaman (1-100)"  default(10)
// @Param        cursor  query     string  false  "Cursor dari meta.next_cursor"
// @Success      200     {object}  model.CursorResponse{data=[]model.UserResponse}
// @Failure      401     {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403     {object}  model.ErrorResponse  "Akun dinonaktifkan atau bukan admin"
// @Security     BearerAuth
// @Router       /users [get]
func (s *UserService) List(c *fiber.Ctx) error {
	limit, _ := helper.GetPaginationParams(c)
	cursorID := parseCursor(c.Query("cursor"))

	// Ambil limit+1 data — satu data ekstra digunakan untuk mendeteksi ketersediaan halaman berikutnya.
	users, err := s.userRepo.FindAll(c.UserContext(), cursorID, limit)
	if err != nil {
		return helper.Internal("gagal mengambil daftar pengguna")
	}

	// Tentukan next_cursor berdasarkan apakah data ekstra tersedia.
	var nextCursor string
	if len(users) > limit {
		// Ada halaman berikutnya: potong data ekstra dan encode ID terakhir sebagai cursor.
		users = users[:limit]
		nextCursor = helper.EncodeCursor(users[len(users)-1].ID)
	}

	return helper.Paginated(c, users, nextCursor, limit)
}

// Detail godoc
//
// Detail mengembalikan profil lengkap seorang user berdasarkan ID pada path param `:id`.
//
// Response: { success, message, data: UserResponse }
//
// @Summary      Detail pengguna
// @Description  Khusus admin (permission user:manage).
// @Tags         users
// @Produce      json
// @Param        id   path      int  true  "ID pengguna"
// @Success      200  {object}  model.WebResponse{data=model.UserResponse}
// @Failure      400  {object}  model.ErrorResponse  "Parameter id tidak valid"
// @Failure      401  {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403  {object}  model.ErrorResponse  "Akun dinonaktifkan atau bukan admin"
// @Failure      404  {object}  model.ErrorResponse  "Pengguna tidak ditemukan"
// @Security     BearerAuth
// @Router       /users/{id} [get]
func (s *UserService) Detail(c *fiber.Ctx) error {
	id, err := c.ParamsInt("id")
	if err != nil || id <= 0 {
		return helper.BadRequest("parameter id tidak valid")
	}

	user, err := s.userRepo.FindDetailByID(c.UserContext(), int64(id))
	if err != nil {
		return helper.Internal("gagal mengambil data pengguna")
	}
	if user == nil {
		return helper.NotFound("pengguna tidak ditemukan")
	}

	return helper.Success(c, "berhasil mengambil data pengguna", user)
}

// Create godoc
//
// Create membuat user baru dengan role yang ditentukan oleh admin (POST /api/users).
// Berbeda dengan Register, endpoint ini memperbolehkan admin menentukan role secara bebas.
//
// Request body: { nama, email, password, role_id }
// Response: { success, message, data: UserResponse }
//
// @Summary      Buat pengguna baru
// @Description  Khusus admin (permission user:manage). Berbeda dengan register publik, admin menentukan role_id.
// @Tags         users
// @Accept       json
// @Produce      json
// @Param        body  body      model.CreateUserRequest  true  "Data pengguna baru"
// @Success      201   {object}  model.WebResponse{data=model.UserResponse}
// @Failure      400   {object}  model.ErrorResponse  "Body tidak valid, gagal validasi, atau role tidak ditemukan"
// @Failure      401   {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403   {object}  model.ErrorResponse  "Akun dinonaktifkan atau bukan admin"
// @Failure      409   {object}  model.ErrorResponse  "Email sudah terdaftar"
// @Security     BearerAuth
// @Router       /users [post]
func (s *UserService) Create(c *fiber.Ctx) error {
	var req model.CreateUserRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("format request body tidak valid")
	}

	if err := helper.ValidateStruct(&req); err != nil {
		return err
	}

	// 1. Periksa apakah email sudah terdaftar.
	exists, err := s.userRepo.ExistsByEmail(c.UserContext(), req.Email)
	if err != nil {
		return helper.Internal("gagal memeriksa ketersediaan email")
	}
	if exists {
		return helper.Conflict("email sudah terdaftar")
	}

	// 2. Validasi role yang diminta ada di database.
	role, err := s.roleRepo.FindByID(c.UserContext(), req.RoleID)
	if err != nil {
		return helper.Internal("gagal memverifikasi role")
	}
	if role == nil {
		return helper.BadRequest("role tidak ditemukan")
	}

	// 3. Hash password menggunakan bcrypt.
	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		return helper.Internal("gagal mengenkripsi password")
	}

	// 4. Buat entitas user baru (is_active = true secara default).
	newUser := &model.User{
		Nama:         req.Nama,
		Email:        req.Email,
		PasswordHash: string(hashedPassword),
		RoleID:       req.RoleID,
		IsActive:     true,
	}

	if err := s.userRepo.Create(c.UserContext(), newUser); err != nil {
		return helper.Internal("gagal membuat pengguna baru")
	}

	// 5. Kembalikan data user tanpa password_hash.
	res := model.UserResponse{
		ID:        newUser.ID,
		Nama:      newUser.Nama,
		Email:     newUser.Email,
		RoleID:    newUser.RoleID,
		RoleName:  role.Nama,
		IsActive:  newUser.IsActive,
		CreatedAt: newUser.CreatedAt,
		UpdatedAt: newUser.UpdatedAt,
	}

	return helper.Created(c, "pengguna berhasil dibuat", res)
}

// UpdateRole godoc
//
// UpdateRole memperbarui role seorang user (PATCH /api/users/:id/role).
//
// Admin aktif terakhir tidak boleh diturunkan rolenya (409), termasuk oleh dirinya sendiri,
// supaya sistem tidak terkunci tanpa admin. Pengecekan dan perubahan dilakukan dalam satu
// transaksi dengan mengunci seluruh admin aktif (FOR UPDATE), sehingga dua request yang
// bersamaan tidak bisa sama-sama lolos.
//
// Request body: { role_id }
// Response: { success, message, data: UserResponse }
//
// @Summary      Ubah role pengguna
// @Description  Khusus admin (permission user:manage). Admin aktif terakhir tidak bisa diturunkan rolenya.
// @Tags         users
// @Accept       json
// @Produce      json
// @Param        id    path      int                         true  "ID pengguna"
// @Param        body  body      model.UpdateUserRoleRequest  true  "Role baru"
// @Success      200   {object}  model.WebResponse{data=model.UserResponse}
// @Failure      400   {object}  model.ErrorResponse  "Parameter id/body tidak valid atau role tidak ditemukan"
// @Failure      401   {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403   {object}  model.ErrorResponse  "Akun dinonaktifkan atau bukan admin"
// @Failure      404   {object}  model.ErrorResponse  "Pengguna tidak ditemukan"
// @Failure      409   {object}  model.ErrorResponse  "Tidak bisa mengubah admin terakhir"
// @Security     BearerAuth
// @Router       /users/{id}/role [patch]
func (s *UserService) UpdateRole(c *fiber.Ctx) error {
	id, err := c.ParamsInt("id")
	if err != nil || id <= 0 {
		return helper.BadRequest("parameter id tidak valid")
	}

	var req model.UpdateUserRoleRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("format request body tidak valid")
	}

	if err := helper.ValidateStruct(&req); err != nil {
		return err
	}

	// Validasi role yang diminta ada di database.
	role, err := s.roleRepo.FindByID(c.UserContext(), req.RoleID)
	if err != nil {
		return helper.Internal("gagal memverifikasi role")
	}
	if role == nil {
		return helper.BadRequest("role tidak ditemukan")
	}

	ctx := c.UserContext()
	var updatedUser *model.UserResponse

	err = s.tx.InTx(ctx, func(tx repository.AccountTx) error {
		// Kunci admin aktif LEBIH DULU, lalu baca target. Urutan ini membuat target yang
		// berstatus admin aktif pasti ikut terkunci selama pengecekan.
		admins, err := tx.LockActiveAdmins(ctx)
		if err != nil {
			return err
		}

		target, err := tx.FindUserDetailByID(ctx, int64(id))
		if err != nil {
			return err
		}
		if target == nil {
			return helper.NotFound("pengguna tidak ditemukan")
		}

		turunDariAdmin := target.RoleName == model.RoleAdmin && target.IsActive && role.Nama != model.RoleAdmin
		if turunDariAdmin && len(admins) <= 1 {
			return helper.Conflict(pesanAdminTerakhir)
		}

		if err := tx.UpdateUserRole(ctx, int64(id), req.RoleID); err != nil {
			return err
		}

		updatedUser, err = tx.FindUserDetailByID(ctx, int64(id))
		return err
	})
	if err != nil {
		return s.mapUpdateError(err, "gagal memperbarui role pengguna")
	}

	return helper.Success(c, "role pengguna berhasil diperbarui", updatedUser)
}

// UpdateStatus godoc
//
// UpdateStatus mengaktifkan atau menonaktifkan akun user (PATCH /api/users/:id/status).
//
// Menonaktifkan akun juga mencabut seluruh refresh token milik user itu dalam transaksi yang
// sama (access token yang masih berlaku langsung ditolak oleh middleware.Auth).
// Admin aktif terakhir tidak boleh dinonaktifkan (409), termasuk oleh dirinya sendiri.
//
// Request body: { is_active: true|false }
// Response: { success, message, data: UserResponse }
//
// @Summary      Aktifkan atau nonaktifkan pengguna
// @Description  Khusus admin (permission user:manage). Menonaktifkan akun mencabut semua refresh token-nya dan token akses langsung ditolak. Admin aktif terakhir tidak bisa dinonaktifkan.
// @Tags         users
// @Accept       json
// @Produce      json
// @Param        id    path      int                           true  "ID pengguna"
// @Param        body  body      model.UpdateUserStatusRequest  true  "Status baru"
// @Success      200   {object}  model.WebResponse{data=model.UserResponse}
// @Failure      400   {object}  model.ErrorResponse  "Parameter id/body tidak valid"
// @Failure      401   {object}  model.ErrorResponse  "Token tidak ada atau tidak valid"
// @Failure      403   {object}  model.ErrorResponse  "Akun dinonaktifkan atau bukan admin"
// @Failure      404   {object}  model.ErrorResponse  "Pengguna tidak ditemukan"
// @Failure      409   {object}  model.ErrorResponse  "Tidak bisa mengubah admin terakhir"
// @Security     BearerAuth
// @Router       /users/{id}/status [patch]
func (s *UserService) UpdateStatus(c *fiber.Ctx) error {
	id, err := c.ParamsInt("id")
	if err != nil || id <= 0 {
		return helper.BadRequest("parameter id tidak valid")
	}

	var req model.UpdateUserStatusRequest
	if err := c.BodyParser(&req); err != nil {
		return helper.BadRequest("format request body tidak valid")
	}

	if err := helper.ValidateStruct(&req); err != nil {
		return err
	}

	isActive := *req.IsActive
	ctx := c.UserContext()
	var updatedUser *model.UserResponse

	err = s.tx.InTx(ctx, func(tx repository.AccountTx) error {
		admins, err := tx.LockActiveAdmins(ctx)
		if err != nil {
			return err
		}

		target, err := tx.FindUserDetailByID(ctx, int64(id))
		if err != nil {
			return err
		}
		if target == nil {
			return helper.NotFound("pengguna tidak ditemukan")
		}

		nonaktifkanAdmin := target.RoleName == model.RoleAdmin && target.IsActive && !isActive
		if nonaktifkanAdmin && len(admins) <= 1 {
			return helper.Conflict(pesanAdminTerakhir)
		}

		if err := tx.UpdateUserStatus(ctx, int64(id), isActive); err != nil {
			return err
		}

		// Akun nonaktif tidak boleh bisa menukar refresh token menjadi access token baru.
		if !isActive {
			if err := tx.RevokeAllTokensByUserID(ctx, int64(id)); err != nil {
				return err
			}
		}

		updatedUser, err = tx.FindUserDetailByID(ctx, int64(id))
		return err
	})
	if err != nil {
		return s.mapUpdateError(err, "gagal memperbarui status pengguna")
	}

	statusMsg := "pengguna berhasil diaktifkan"
	if !isActive {
		statusMsg = "pengguna berhasil dinonaktifkan"
	}

	return helper.Success(c, statusMsg, updatedUser)
}

// mapUpdateError mengubah error dari transaksi menjadi error response:
// AppError (404, 409, ...) diteruskan apa adanya, pgx.ErrNoRows menjadi 404,
// sisanya 500 dengan pesan generik (detail error database tidak dibocorkan ke client).
func (s *UserService) mapUpdateError(err error, pesan500 string) error {
	if appErr := helper.AsAppError(err); appErr != nil {
		return appErr
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return helper.NotFound("pengguna tidak ditemukan")
	}
	return helper.Internal(pesan500)
}
