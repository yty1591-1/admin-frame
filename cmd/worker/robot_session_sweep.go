package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/infrastructure/persistence"
	"github.com/admin-frame/admin-frame/pkg/db"
)

type robotSessionSweepOptions struct {
	Enabled    bool
	BatchSize  int
	MaxBatches int
	Timeout    time.Duration
}

func registerRobotSessionSweepFlags(fs *flag.FlagSet) *robotSessionSweepOptions {
	opts := &robotSessionSweepOptions{}
	fs.BoolVar(&opts.Enabled, "robot-session-sweep", false, "删除过期隧道会话后退出")
	fs.IntVar(&opts.BatchSize, "robot-session-sweep-batch-size", 500, "每批最多删除的会话数（1..10000）")
	fs.IntVar(&opts.MaxBatches, "robot-session-sweep-max-batches", 10, "本次最多执行的批数（1..1000）")
	fs.DurationVar(&opts.Timeout, "robot-session-sweep-timeout", time.Minute, "本次清理的总时间上限（最大15m）")
	return opts
}

func (o robotSessionSweepOptions) validate() error {
	if !o.Enabled {
		return nil
	}
	if o.BatchSize < 1 || o.BatchSize > 10000 || o.MaxBatches < 1 || o.MaxBatches > 1000 || o.Timeout <= 0 || o.Timeout > 15*time.Minute {
		return fmt.Errorf("robot-session-sweep requires batch-size=1..10000, max-batches=1..1000 and timeout=(0,15m]")
	}
	return nil
}

type expiredSessionSweeper interface {
	SweepExpired(context.Context, time.Time, int) (int, error)
}

func runRobotSessionSweep(ctx context.Context, database *db.DB, opts robotSessionSweepOptions, logger *slog.Logger) error {
	if err := opts.validate(); err != nil {
		return err
	}
	if database == nil || database.Driver() != "mysql" {
		return fmt.Errorf("robot-session-sweep requires a persistent MySQL database")
	}
	repo, err := persistence.NewTunnelSessionRepository(database.SQL())
	if err != nil {
		return err
	}
	deleted, batches, err := sweepRobotSessions(ctx, repo, opts)
	logger.Info("robot session sweep finished", "deleted", deleted, "batches", batches, "batch_size", opts.BatchSize, "max_batches", opts.MaxBatches, "error", err)
	return err
}

func sweepRobotSessions(ctx context.Context, repo expiredSessionSweeper, opts robotSessionSweepOptions) (deleted, batches int, err error) {
	if err = opts.validate(); err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, opts.Timeout)
	defer cancel()
	// 固定截止时刻；执行期间新过期的记录留给下一轮，避免无限追赶。
	before := time.Now().UTC()
	for batches < opts.MaxBatches {
		if err = ctx.Err(); err != nil {
			return
		}
		var count int
		count, err = repo.SweepExpired(ctx, before, opts.BatchSize)
		if err != nil {
			return
		}
		batches++
		deleted += count
		if count < opts.BatchSize {
			return
		}
	}
	return
}
