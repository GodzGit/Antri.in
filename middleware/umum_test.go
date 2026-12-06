package middleware_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/GodzGit/Antri.in/helper"
	"github.com/GodzGit/Antri.in/middleware"
)

type hasilUji struct {
	status int
	header http.Header
	body   map[string]any
}

func kirim(t *testing.T, app *fiber.App, req *http.Request) hasilUji {
	t.Helper()
	resp, err := app.Test(req, -1)
	if err != nil {
		t.Fatalf("request gagal: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	return hasilUji{status: resp.StatusCode, header: resp.Header, body: body}
}

func kodeError(h hasilUji) string {
	e, _ := h.body["error"].(map[string]any)
	s, _ := e["code"].(string)
	return s
}

func TestRecoverMengubahPanicJadi500(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: middleware.ErrorHandler()})
	app.Use(middleware.Recover())
	app.Get("/panik", func(c *fiber.Ctx) error { panic("rusak") })
	app.Get("/sehat", func(c *fiber.Ctx) error { return c.SendString("ok") })

	h := kirim(t, app, httptest.NewRequest(http.MethodGet, "/panik", nil))
	if h.status != http.StatusInternalServerError || h.body["success"] != false {
		t.Fatalf("panic: status %d body %v, mau 500 JSON gagal", h.status, h.body)
	}
	if kodeError(h) == "" {
		t.Fatalf("response panic tidak memakai format error standar: %v", h.body)
	}
	if h := kirim(t, app, httptest.NewRequest(http.MethodGet, "/sehat", nil)); h.status != http.StatusOK {
		t.Fatalf("server tidak melayani request setelah panic: %d", h.status)
	}
}

func TestRequestIDDikirimDanDipertahankan(t *testing.T) {
	app := fiber.New()
	app.Use(middleware.RequestID())
	app.Get("/x", func(c *fiber.Ctx) error { return c.SendString("ok") })

	pertama := kirim(t, app, httptest.NewRequest(http.MethodGet, "/x", nil)).header.Get(middleware.HeaderRequestID)
	kedua := kirim(t, app, httptest.NewRequest(http.MethodGet, "/x", nil)).header.Get(middleware.HeaderRequestID)
	if pertama == "" || kedua == "" || pertama == kedua {
		t.Fatalf("request id harus ada dan unik, dapat %q dan %q", pertama, kedua)
	}

	req := httptest.NewRequest(http.MethodGet, "/x", nil)
	req.Header.Set(middleware.HeaderRequestID, "dari-klien-123")
	if got := kirim(t, app, req).header.Get(middleware.HeaderRequestID); got != "dari-klien-123" {
		t.Fatalf("request id dari klien = %q, mau dipertahankan", got)
	}
}

func TestCORS(t *testing.T) {
	tests := []struct {
		name     string
		origins  string
		origin   string
		wantAllo string
	}{
		{"default semua origin", "", "http://contoh.test", "*"},
		{"origin terdaftar", "http://app.test,http://admin.test", "http://admin.test", "http://admin.test"},
		{"origin tidak terdaftar", "http://app.test", "http://jahat.test", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app := fiber.New()
			app.Use(middleware.CORS(tt.origins))
			app.Get("/x", func(c *fiber.Ctx) error { return c.SendString("ok") })

			req := httptest.NewRequest(http.MethodOptions, "/x", nil)
			req.Header.Set("Origin", tt.origin)
			req.Header.Set("Access-Control-Request-Method", http.MethodGet)
			req.Header.Set("Access-Control-Request-Headers", "Authorization")
			h := kirim(t, app, req)
			if got := h.header.Get("Access-Control-Allow-Origin"); got != tt.wantAllo {
				t.Fatalf("Allow-Origin = %q, mau %q", got, tt.wantAllo)
			}
			if tt.wantAllo != "" && !strings.Contains(h.header.Get("Access-Control-Allow-Headers"), "Authorization") {
				t.Fatalf("header Authorization tidak diizinkan: %q", h.header.Get("Access-Control-Allow-Headers"))
			}
		})
	}
}

func appLogin(batas fiber.Handler) *fiber.App {
	app := fiber.New(fiber.Config{ErrorHandler: middleware.ErrorHandler()})
	app.Post("/login", batas, func(c *fiber.Ctx) error {
		var body struct {
			Password string `json:"password"`
		}
		_ = c.BodyParser(&body)
		if body.Password != "benar" {
			return helper.Unauthorized("email atau password salah")
		}
		return c.JSON(fiber.Map{"success": true})
	})
	return app
}

func login(t *testing.T, app *fiber.App, email, password string) hasilUji {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/login",
		strings.NewReader(`{"email":"`+email+`","password":"`+password+`"}`))
	req.Header.Set("Content-Type", "application/json")
	return kirim(t, app, req)
}

func TestBatasiLoginMenolakSetelahGagalBerulang(t *testing.T) {
	app := appLogin(middleware.BatasiLogin(3, time.Minute))
	for i := 1; i <= 3; i++ {
		if h := login(t, app, "a@x.test", "salah"); h.status != http.StatusUnauthorized {
			t.Fatalf("percobaan %d: status %d, mau 401", i, h.status)
		}
	}
	h := login(t, app, "a@x.test", "benar")
	if h.status != http.StatusTooManyRequests || kodeError(h) != "TERLALU_BANYAK_PERCOBAAN" {
		t.Fatalf("setelah batas: status %d kode %q, mau 429 TERLALU_BANYAK_PERCOBAAN", h.status, kodeError(h))
	}
	if h.header.Get("Retry-After") == "" {
		t.Fatalf("header Retry-After kosong")
	}
	if h := login(t, app, " A@X.test ", "salah"); h.status != http.StatusTooManyRequests {
		t.Fatalf("email beda huruf besar/spasi lolos dari batas: status %d", h.status)
	}
	if h := login(t, app, "b@x.test", "benar"); h.status != http.StatusOK {
		t.Fatalf("email lain ikut diblokir: status %d", h.status)
	}
}

func TestBatasiLoginTidakMenghitungLoginBerhasil(t *testing.T) {
	app := appLogin(middleware.BatasiLogin(2, time.Minute))
	for i := 1; i <= 5; i++ {
		if h := login(t, app, "a@x.test", "benar"); h.status != http.StatusOK {
			t.Fatalf("login berhasil ke-%d: status %d, mau 200", i, h.status)
		}
	}
}

func TestBatasiLoginDibukaLagiSetelahJendela(t *testing.T) {
	jam := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	app := appLogin(middleware.BatasiLoginDenganJam(2, time.Minute, func() time.Time { return jam }))

	login(t, app, "a@x.test", "salah")
	jam = jam.Add(30 * time.Second)
	login(t, app, "a@x.test", "salah")
	h := login(t, app, "a@x.test", "benar")
	if h.status != http.StatusTooManyRequests || h.header.Get("Retry-After") != "30" {
		t.Fatalf("status %d Retry-After %q, mau 429 dan 30", h.status, h.header.Get("Retry-After"))
	}

	jam = jam.Add(29 * time.Second)
	if h := login(t, app, "a@x.test", "benar"); h.status != http.StatusTooManyRequests {
		t.Fatalf("sebelum jendela habis: status %d, mau 429", h.status)
	}
	jam = jam.Add(time.Second)
	if h := login(t, app, "a@x.test", "benar"); h.status != http.StatusOK {
		t.Fatalf("setelah jendela habis: status %d, mau 200", h.status)
	}
}

func TestBatasiLoginMenghitungResponseGagalTanpaError(t *testing.T) {
	app := fiber.New(fiber.Config{ErrorHandler: middleware.ErrorHandler()})
	app.Post("/login", middleware.BatasiLogin(1, time.Minute), func(c *fiber.Ctx) error {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"success": false})
	})
	login(t, app, "a@x.test", "apa-saja")
	if h := login(t, app, "a@x.test", "apa-saja"); h.status != http.StatusTooManyRequests {
		t.Fatalf("status %d, mau 429", h.status)
	}
}
