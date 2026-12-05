package route

import (
	"github.com/gofiber/fiber/v2"

	"github.com/GodzGit/Antri.in/app/model"
	"github.com/GodzGit/Antri.in/app/service"
	"github.com/GodzGit/Antri.in/middleware"
)

// RegisterUserRoutes mendaftarkan seluruh endpoint manajemen user pada group /api/users.
// Seluruh endpoint memerlukan autentikasi (JWT) dan permission "user:manage" (khusus admin).
//
// Endpoint yang tersedia:
//   - GET    /api/users          → daftar semua user (cursor pagination: ?limit=&cursor=)
//   - GET    /api/users/:id      → detail satu user berdasarkan ID
//   - POST   /api/users          → buat user baru dengan role yang ditentukan admin
//   - PATCH  /api/users/:id/role → ubah role seorang user
//   - PATCH  /api/users/:id/status → aktifkan atau nonaktifkan akun user
//
// auth adalah middleware.Auth yang sama dengan route lain (sudah memeriksa status akun),
// dibuat sekali di route.Setup.
func RegisterUserRoutes(api fiber.Router, svc *service.UserService, auth fiber.Handler) {
	// Middleware chain yang berlaku untuk semua endpoint user:
	// 1. auth                                              — validasi Bearer token + status akun, isi Locals
	// 2. RequirePermission(PermissionUserManage)            — pastikan role adalah admin
	permMiddleware := middleware.RequirePermission(model.PermissionUserManage)

	users := api.Group("/users", auth, permMiddleware)

	users.Get("/", svc.List)
	users.Get("/:id", svc.Detail)
	users.Post("/", svc.Create)
	users.Patch("/:id/role", svc.UpdateRole)
	users.Patch("/:id/status", svc.UpdateStatus)
}
