package route

import (
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/GodzGit/Antri.in/app/service"
	"github.com/GodzGit/Antri.in/helper"
	"github.com/GodzGit/Antri.in/middleware"
)

const (
	BatasLoginGagal   = 5
	JendelaLoginGagal = time.Minute
)

// Deps menampung semua service yang dibutuhkan oleh route aplikasi.
type Deps struct {
	Auth    *service.AuthService
	User    *service.UserService
	Layanan *service.LayananService
	Loket   *service.LoketService
	Tiket   *service.TiketService

	// UserStatus dipakai middleware.Auth untuk menolak akun yang dinonaktifkan.
	// Wajib diisi (biasanya repository.UserRepository).
	UserStatus middleware.StatusChecker

	Notifikasi *service.NotifikasiService
	Estimasi   *service.EstimasiService
	Riwayat    *service.RiwayatService
	Statistik  *service.StatistikService
}

// Setup mendaftarkan semua route aplikasi.
func Setup(app *fiber.App, deps Deps, jwtSecret string) {
	app.Get("/health", func(ctx *fiber.Ctx) error {
		return helper.Success(ctx, "server sehat", fiber.Map{
			"status": "ok",
		})
	})

	api := app.Group("/api")

	auth := middleware.Auth(jwtSecret, deps.UserStatus)

	// ===== SLOT PENDAFTARAN ROUTE =====
	api.Use("/auth/login", middleware.BatasiLogin(BatasLoginGagal, JendelaLoginGagal))
	RegisterAuthRoutes(api, deps.Auth, auth)
	RegisterUserRoutes(api, deps.User, auth)

	if deps.Layanan != nil {
		RegisterLayananRoutes(api, deps.Layanan, auth, middleware.RequirePermission)
	}

	if deps.Loket != nil {
		RegisterLoketRoutes(api, deps.Loket, auth, middleware.RequirePermission)
	}
	if deps.Tiket != nil {
		RegisterTiketRoutes(api, deps.Tiket, auth, middleware.RequirePermission)
	}

	if deps.Notifikasi != nil {
		RegisterNotifikasiRoutes(api, deps.Notifikasi, auth, middleware.RequirePermission)
	}
	if deps.Estimasi != nil && deps.Riwayat != nil && deps.Statistik != nil {
		RegisterStatistikRoutes(api, deps.Estimasi, deps.Riwayat, deps.Statistik, auth, middleware.RequirePermission)
	}
	RegisterSwaggerRoutes(app)
	// =================================

	app.Get("/", func(ctx *fiber.Ctx) error {
		return helper.Success(ctx, "ANTRI.IN API", fiber.Map{
			"health": "/health",
		})
	})
}
