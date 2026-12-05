package middleware_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/jackc/pgx/v5"

	"github.com/GodzGit/Antri.in/helper"
	"github.com/GodzGit/Antri.in/middleware"
)

const secretUji = "rahasia-uji-minimal-32-karakter-panjangnya"

type statusFake struct {
	aktif bool
	err   error
	dicek []int64
}

func (s *statusFake) IsActive(_ context.Context, id int64) (bool, error) {
	s.dicek = append(s.dicek, id)
	return s.aktif, s.err
}

func panggil(t *testing.T, checker middleware.StatusChecker, header string) (int, string) {
	t.Helper()
	app := fiber.New(fiber.Config{ErrorHandler: middleware.ErrorHandler()})
	app.Get("/x", middleware.Auth(secretUji, checker), func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{"user_id": c.Locals("user_id"), "role": c.Locals("role")})
	})

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	if header != "" {
		req.Header.Set("Authorization", header)
	}
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	buf := make([]byte, 512)
	n, _ := resp.Body.Read(buf)
	return resp.StatusCode, string(buf[:n])
}

func tokenUji(t *testing.T) string {
	t.Helper()
	tok, err := helper.GenerateAccessToken(7, "a@b.c", "petugas", secretUji, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestAuth_Tabel(t *testing.T) {
	tests := []struct {
		name       string
		checker    *statusFake
		header     func(t *testing.T) string
		wantStatus int
		wantDicek  bool
	}{
		{"aktif", &statusFake{aktif: true}, func(t *testing.T) string { return "Bearer " + tokenUji(t) }, 200, true},
		{"nonaktif", &statusFake{aktif: false}, func(t *testing.T) string { return "Bearer " + tokenUji(t) }, 403, true},
		{"user tidak ada", &statusFake{err: pgx.ErrNoRows}, func(t *testing.T) string { return "Bearer " + tokenUji(t) }, 401, true},
		{"user tidak ada (dibungkus)", &statusFake{err: errors.Join(errors.New("x"), pgx.ErrNoRows)}, func(t *testing.T) string { return "Bearer " + tokenUji(t) }, 401, true},
		{"database error", &statusFake{err: errors.New("putus")}, func(t *testing.T) string { return "Bearer " + tokenUji(t) }, 500, true},
		{"tanpa header", &statusFake{aktif: true}, func(*testing.T) string { return "" }, 401, false},
		{"bukan Bearer", &statusFake{aktif: true}, func(t *testing.T) string { return "Basic " + tokenUji(t) }, 401, false},
		{"token palsu", &statusFake{aktif: true}, func(*testing.T) string { return "Bearer abc.def.ghi" }, 401, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, _ := panggil(t, tt.checker, tt.header(t))
			if code != tt.wantStatus {
				t.Fatalf("status = %d, mau %d", code, tt.wantStatus)
			}
			if got := len(tt.checker.dicek) > 0; got != tt.wantDicek {
				t.Errorf("status akun dicek = %v, mau %v", got, tt.wantDicek)
			}
			if tt.wantDicek && tt.checker.dicek[0] != 7 {
				t.Errorf("yang dicek user %d, mau 7 (dari klaim token)", tt.checker.dicek[0])
			}
		})
	}
}

func TestAuth_LocalsTerisi(t *testing.T) {
	code, body := panggil(t, &statusFake{aktif: true}, "Bearer "+tokenUji(t))
	if code != 200 || body == "" {
		t.Fatalf("status = %d", code)
	}
	if want := `{"role":"petugas","user_id":7}`; body != want {
		t.Errorf("body = %s, mau %s", body, want)
	}
}

func TestAuth_CheckerNilPanic(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("Auth dengan checker nil harus panic saat dibuat (konfigurasi salah harus langsung ketahuan)")
		}
	}()
	middleware.Auth(secretUji, nil)
}
