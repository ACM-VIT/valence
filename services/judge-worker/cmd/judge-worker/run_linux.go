package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"time"

	"connectrpc.com/connect"
	"github.com/caarlos0/env/v11"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/ACM-VIT/valence/gen/go/valence/v1/valencev1connect"
	"github.com/ACM-VIT/valence/pkg/blob"
	"github.com/ACM-VIT/valence/pkg/lang"
	"github.com/ACM-VIT/valence/pkg/queue/pgqueue"
	"github.com/ACM-VIT/valence/pkg/server"
	"github.com/ACM-VIT/valence/services/judge-worker/internal/engine"
	"github.com/ACM-VIT/valence/services/judge-worker/internal/sandbox"
	"github.com/ACM-VIT/valence/services/judge-worker/internal/testcache"
	"github.com/ACM-VIT/valence/services/judge-worker/internal/worker"
)

type workerConfig struct {
	DatabaseURL    string `env:"DATABASE_URL,notEmpty"`
	JudgeAPIURL    string `env:"JUDGE_API_URL,notEmpty"`
	JudgeSecret    string `env:"JUDGE_SECRET,notEmpty"`
	BlobDir        string `env:"BLOB_DIR" envDefault:".data/blobs"`
	MaxCodeKiB     int    `env:"MAX_CODE_KIB" envDefault:"64"`
	TestCacheBytes int64  `env:"JUDGE_TEST_CACHE_BYTES" envDefault:"268435456"`
}

func runWorker(ctx context.Context, addr string, languages *lang.Registry) error {
	var cfg workerConfig
	if err := env.Parse(&cfg); err != nil {
		return fmt.Errorf("worker config: %w", err)
	}
	u, err := url.Parse(cfg.JudgeAPIURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return errors.New("JUDGE_API_URL must be an HTTP or HTTPS URL")
	}
	if cfg.MaxCodeKiB <= 0 || cfg.MaxCodeKiB > math.MaxInt/1024 {
		return errors.New("MAX_CODE_KIB is out of range")
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("database: %w", err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("database: %w", err)
	}

	blobs, err := blob.NewLocal(cfg.BlobDir)
	if err != nil {
		return fmt.Errorf("blob store: %w", err)
	}
	box, err := sandbox.NewIsolate(0)
	if err != nil {
		return err
	}
	cache, err := testcache.New(blobs, cfg.TestCacheBytes)
	if err != nil {
		return fmt.Errorf("JUDGE_TEST_CACHE_BYTES: %w", err)
	}
	defer cache.Close()
	runner := engine.New(box, languages, cache)
	jobs := pgqueue.New(pool)
	defer jobs.Close()
	loader := worker.NewLoader(pool, blobs, cfg.MaxCodeKiB*1024)
	loop := worker.New(jobs, judgeClient(cfg.JudgeAPIURL, cfg.JudgeSecret), loader, runner.Judge)

	mux := http.NewServeMux()
	server.Health(mux, pool.Ping)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		loop.Run(ctx)
	}()
	err = server.Run(ctx, addr, mux, 30*time.Second)
	cancel()
	<-done
	return err
}

func judgeClient(baseURL, secret string) valencev1connect.JudgeServiceClient {
	auth := connect.UnaryInterceptorFunc(func(next connect.UnaryFunc) connect.UnaryFunc {
		return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
			req.Header().Set("Authorization", "Bearer "+secret)
			return next(ctx, req)
		}
	})
	return valencev1connect.NewJudgeServiceClient(&http.Client{Timeout: 10 * time.Second}, baseURL, connect.WithInterceptors(auth))
}
