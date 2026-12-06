package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"

	"github.com/GodzGit/Antri.in/app/repository"
	"github.com/GodzGit/Antri.in/app/service"
	"github.com/GodzGit/Antri.in/config"
	"github.com/GodzGit/Antri.in/database"
	"github.com/GodzGit/Antri.in/middleware"
	"github.com/GodzGit/Antri.in/route"
	"github.com/GodzGit/Antri.in/worker"
)

func main() {
	if err := run(); err != nil {
		log.Fatalf("FATAL: %v", err)
	}
	log.Println("Server berhenti dengan rapi.")
}

func run() error {
	cfg := config.Load()

	// Context yang akan dibatalkan saat ada sinyal SIGINT/SIGTERM (Ctrl+C atau Docker stop)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// ===== PostgreSQL =====
	pgPool, err := database.ConnectPostgres(ctx, cfg.DB)
	if err != nil {
		return fmt.Errorf("gagal koneksi PostgreSQL: %w", err)
	}
	log.Println("PostgreSQL terhubung")
	defer pgPool.Close()

	// ===== Seeder Role dan Permission =====
	if err := database.SeedRolesAndPermissions(ctx, pgPool); err != nil {
		return fmt.Errorf("seeder role dan permission gagal: %w", err)
	}

	// ===== Seeder Admin Awal (dari ADMIN_EMAIL dan ADMIN_PASSWORD) =====
	if err := database.SeedAdmin(ctx, pgPool, os.Getenv("ADMIN_EMAIL"), os.Getenv("ADMIN_PASSWORD")); err != nil {
		return fmt.Errorf("seeder admin gagal: %w", err)
	}

	// ===== Repository Auth dan User =====
	userRepo := repository.NewUserRepository(pgPool)
	roleRepo := repository.NewRoleRepository(pgPool)
	tokenRepo := repository.NewTokenRepository(pgPool)
	txManager := repository.NewTxManager(pgPool)
	accountTx := repository.NewAccountTxManager(txManager, userRepo, tokenRepo)

	// ===== Muat Permission dari Database =====
	if err := middleware.LoadPermissions(ctx, roleRepo); err != nil {
		return fmt.Errorf("gagal memuat permission: %w", err)
	}

	// ===== Service Auth dan User =====
	authSvc := service.NewAuthService(
		userRepo,
		roleRepo,
		tokenRepo,
		accountTx,
		cfg.JWT,
	)

	userSvc := service.NewUserService(
		userRepo,
		roleRepo,
		accountTx,
	)

	// ===== MongoDB (non-fatal dulu) =====
	mongoClient, err := database.ConnectMongo(ctx, cfg.Mongo)
	mongoSiap := err == nil
	if err != nil {
		log.Printf("MongoDB tidak terhubung: %v", err)
	} else {
		log.Println("MongoDB terhubung")
		defer func() {
			if err := mongoClient.Disconnect(context.Background()); err != nil {
				log.Printf("gagal menutup MongoDB: %v", err)
			}
		}()
	}

	// ===== Redis (non-fatal dulu) =====
	redisClient, err := database.ConnectRedis(ctx, cfg.Redis)
	redisSiap := err == nil
	if err != nil {
		log.Printf("Redis tidak terhubung: %v", err)
	} else {
		log.Println("Redis terhubung")
		defer redisClient.Close()
	}

	// ===== Fiber App =====
	app := fiber.New(fiber.Config{
		ErrorHandler: middleware.ErrorHandler(),
	})

	app.Use(middleware.Recover())
	app.Use(middleware.RequestID())
	app.Use(middleware.Logger())
	app.Use(middleware.CORS(os.Getenv("CORS_ALLOW_ORIGINS")))

	// ===== Repository dan Service Layanan =====
	layananRepo := repository.NewLayananRepository(pgPool)
	layananService := service.NewLayananService(layananRepo)

	// ===== Repository dan Service Loket =====
	loketRepo := repository.NewLoketRepository(pgPool)
	loketService := service.NewLoketService(loketRepo)

	tiketRepo := repository.NewTiketRepository(pgPool)
	outboxRepo := repository.NewOutboxRepository(pgPool)
	tiketService := service.NewTiketService(tiketRepo, layananRepo, outboxRepo, txManager)

	deps := route.Deps{
		Auth:       authSvc,
		User:       userSvc,
		Layanan:    layananService,
		Loket:      loketService,
		Tiket:      tiketService,
		UserStatus: userRepo,
	}

	// ===== Notifikasi, Estimasi, Riwayat, Statistik, dan Worker =====
	infoAntreanRepo := repository.NewInfoAntreanRepository(pgPool)
	deps.Estimasi = service.NewEstimasiService(infoAntreanRepo)
	if mongoSiap {
		mongoDB := mongoClient.Database(cfg.Mongo.DB)
		notifikasiRepo := repository.NewNotifikasiRepository(mongoDB)
		riwayatRepo := repository.NewRiwayatRepository(mongoDB)
		if err := notifikasiRepo.EnsureIndexes(ctx); err != nil {
			return fmt.Errorf("gagal membuat index notifikasi: %w", err)
		}
		if err := riwayatRepo.EnsureIndexes(ctx); err != nil {
			return fmt.Errorf("gagal membuat index riwayat: %w", err)
		}
		deps.Notifikasi = service.NewNotifikasiService(notifikasiRepo)
		deps.Riwayat = service.NewRiwayatService(infoAntreanRepo, riwayatRepo)
		deps.Statistik = service.NewStatistikService(infoAntreanRepo, riwayatRepo)

		if redisSiap {
			stopWorker, err := worker.Start(ctx, worker.Deps{
				Pool:   pgPool,
				Mongo:  mongoDB,
				Redis:  cfg.Redis,
				Logger: slog.Default(),
			})
			if err != nil {
				return fmt.Errorf("gagal menjalankan worker: %w", err)
			}
			log.Println("Worker outbox berjalan")
			defer stopWorker()
		}
	}

	// ===== Daftarkan Route =====
	route.Setup(app, deps, cfg.JWT.Secret)

	// ===== Jalankan Server =====
	addr := ":" + cfg.App.Port
	go func() {
		log.Printf("ANTRI.IN API berjalan di http://localhost%s", addr)
		if err := app.Listen(addr); err != nil && !errors.Is(err, fiber.ErrServiceUnavailable) {
			log.Printf("Server berhenti: %v", err)
		}
	}()

	// Tunggu sinyal berhenti (Ctrl+C / SIGTERM)
	<-ctx.Done()
	log.Println("Sinyal berhenti diterima, mematikan server...")

	// Beri waktu 10 detik untuk menyelesaikan request yang sedang berjalan
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	if err := app.ShutdownWithContext(shutdownCtx); err != nil {
		log.Printf("gagal shutdown Fiber: %v", err)
	}

	return nil
}