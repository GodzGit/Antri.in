package route

import (
	"github.com/gofiber/fiber/v2"

	"github.com/GodzGit/Antri.in/app/service"
)

// RegisterAuthRoutes mendaftarkan seluruh endpoint autentikasi pada group /api/auth.
//
// Endpoint yang tersedia:
//   - POST /api/auth/register  → publik, mendaftarkan akun baru (role default: pengunjung)
//   - POST /api/auth/login     → publik, mengautentikasi user dan mengembalikan token
//   - POST /api/auth/refresh   → publik, merotasi refresh token dan access token
//   - POST /api/auth/logout    → memerlukan auth, mencabut refresh token
//   - GET  /api/auth/me        → memerlukan auth, mengembalikan profil user yang sedang login
//
// auth adalah middleware.Auth yang sama dengan route lain (sudah memeriksa status akun),
// dibuat sekali di route.Setup.
func RegisterAuthRoutes(api fiber.Router, svc *service.AuthService, auth fiber.Handler) {
	group := api.Group("/auth")

	// Endpoint publik — tidak memerlukan token.
	group.Post("/register", svc.Register)
	group.Post("/login", svc.Login)
	group.Post("/refresh", svc.RefreshToken)

	// Endpoint terproteksi — memerlukan access token yang valid.
	group.Post("/logout", auth, svc.Logout)
	group.Get("/me", auth, svc.Me)
}
