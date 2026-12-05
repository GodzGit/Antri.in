package middleware

import (
	"context"
	"errors"
	"strings"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"github.com/GodzGit/Antri.in/helper"
)

// StatusChecker memeriksa apakah akun pemilik token masih aktif.
// Diimplementasikan oleh repository.UserRepository (query SELECT is_active FROM users WHERE id = $1).
//
// Kontrak: kembalikan error yang membungkus pgx.ErrNoRows jika user tidak ada.
type StatusChecker interface {
	IsActive(ctx context.Context, userID int64) (bool, error)
}

// Auth adalah middleware untuk memeriksa dan memvalidasi access token JWT pada request.
// Middleware ini mengekstrak Bearer token dari header Authorization,
// memverifikasi keabsahannya menggunakan helper.ValidateAccessToken,
// memastikan akun pemilik token masih aktif, lalu menyimpan klaim pengguna
// (user_id, role, email) ke dalam context Locals Fiber.
//
// Pemeriksaan status dilakukan pada setiap request (bukan hanya saat login/refresh) supaya
// akun yang dinonaktifkan admin langsung ditolak, tidak menunggu access token kedaluwarsa.
// Jika pemeriksaan status gagal karena error database, request ditolak (fail closed).
//
// checker wajib diisi; nil menyebabkan panic saat middleware dibuat (saat route didaftarkan),
// supaya kesalahan konfigurasi langsung ketahuan dan bukan melewatkan pemeriksaan diam-diam.
func Auth(secret string, checker StatusChecker) fiber.Handler {
	if checker == nil {
		panic("middleware.Auth: StatusChecker tidak boleh nil")
	}

	return func(ctx *fiber.Ctx) error {
		authHeader := ctx.Get("Authorization")
		if authHeader == "" {
			return helper.Unauthorized("header Authorization tidak ditemukan")
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
			return helper.Unauthorized("format header Authorization harus 'Bearer <token>'")
		}

		tokenString := strings.TrimSpace(parts[1])
		if tokenString == "" {
			return helper.Unauthorized("token tidak boleh kosong")
		}

		claims, err := helper.ValidateAccessToken(tokenString, secret)
		if err != nil {
			return helper.Unauthorized("token tidak valid atau telah kedaluwarsa")
		}

		active, err := checker.IsActive(ctx.UserContext(), claims.UserID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return helper.Unauthorized("akun tidak ditemukan")
			}
			return helper.Internal("gagal memeriksa status akun")
		}
		if !active {
			return helper.Forbidden("akun dinonaktifkan")
		}

		// Simpan informasi pengguna ke Locals sesuai kontrak proyek
		ctx.Locals("user_id", claims.UserID)
		ctx.Locals("role", claims.Role)
		ctx.Locals("email", claims.Email)

		return ctx.Next()
	}
}
