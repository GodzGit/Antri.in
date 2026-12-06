package middleware

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/recover"
	"github.com/gofiber/fiber/v2/middleware/requestid"

	"github.com/GodzGit/Antri.in/helper"
)

const HeaderRequestID = "X-Request-ID"

func Recover() fiber.Handler {
	return recover.New(recover.Config{EnableStackTrace: true})
}

func RequestID() fiber.Handler {
	return requestid.New(requestid.Config{Header: HeaderRequestID})
}

func CORS(origins string) fiber.Handler {
	origins = strings.TrimSpace(origins)
	if origins == "" {
		origins = "*"
	}
	return cors.New(cors.Config{
		AllowOrigins:  origins,
		AllowMethods:  "GET,POST,PUT,PATCH,DELETE,OPTIONS",
		AllowHeaders:  "Origin,Content-Type,Accept,Authorization",
		ExposeHeaders: HeaderRequestID + ",Retry-After",
		MaxAge:        3600,
	})
}

type percobaanLogin struct {
	gagal int
	reset time.Time
}

type pembatasLogin struct {
	mu       sync.Mutex
	maks     int
	jendela  time.Duration
	data     map[string]*percobaanLogin
	sapu     time.Time
	sekarang func() time.Time
}

func BatasiLogin(maks int, jendela time.Duration) fiber.Handler {
	return batasiLogin(maks, jendela, time.Now)
}

func batasiLogin(maks int, jendela time.Duration, sekarang func() time.Time) fiber.Handler {
	b := &pembatasLogin{maks: maks, jendela: jendela, data: map[string]*percobaanLogin{}, sekarang: sekarang}
	return func(c *fiber.Ctx) error {
		kunci := kunciLogin(c)
		if sisa := b.tertahan(kunci); sisa > 0 {
			detik := int(math.Ceil(sisa.Seconds()))
			c.Set(fiber.HeaderRetryAfter, strconv.Itoa(detik))
			return helper.NewError(fiber.StatusTooManyRequests, "TERLALU_BANYAK_PERCOBAAN",
				fmt.Sprintf("terlalu banyak percobaan login gagal, coba lagi dalam %d detik", detik))
		}
		err := c.Next()
		if err != nil || c.Response().StatusCode() >= fiber.StatusBadRequest {
			b.catatGagal(kunci)
		}
		return err
	}
}

func (b *pembatasLogin) tertahan(kunci string) time.Duration {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.sekarang()
	p, ok := b.data[kunci]
	if !ok || !now.Before(p.reset) || p.gagal < b.maks {
		return 0
	}
	return p.reset.Sub(now)
}

func (b *pembatasLogin) catatGagal(kunci string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.sekarang()
	if now.After(b.sapu) {
		for k, p := range b.data {
			if !now.Before(p.reset) {
				delete(b.data, k)
			}
		}
		b.sapu = now.Add(b.jendela)
	}
	p, ok := b.data[kunci]
	if !ok || !now.Before(p.reset) {
		p = &percobaanLogin{reset: now.Add(b.jendela)}
		b.data[kunci] = p
	}
	p.gagal++
}

func kunciLogin(c *fiber.Ctx) string {
	var body struct {
		Email string `json:"email"`
	}
	_ = json.Unmarshal(c.Body(), &body)
	return c.IP() + "|" + strings.ToLower(strings.TrimSpace(body.Email))
}
