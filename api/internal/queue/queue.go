// Package queue is a small job queue on Redis Streams with a consumer group,
// so several workers can share the load and unacknowledged jobs get reclaimed.
package queue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

const (
	stream    = "docflow:jobs"
	group     = "workers"
	claimIdle = 10 * time.Minute
)

type Job struct {
	DocumentID string
	Attempt    int
}

type Queue struct {
	rdb      *redis.Client
	consumer string
}

func New(ctx context.Context, url string) (*Queue, error) {
	opts, err := redis.ParseURL(url)
	if err != nil {
		return nil, err
	}
	rdb := redis.NewClient(opts)
	if err := rdb.Ping(ctx).Err(); err != nil {
		return nil, fmt.Errorf("ping redis: %w", err)
	}
	err = rdb.XGroupCreateMkStream(ctx, stream, group, "0").Err()
	if err != nil && !strings.HasPrefix(err.Error(), "BUSYGROUP") {
		return nil, err
	}
	host, _ := os.Hostname()
	return &Queue{rdb: rdb, consumer: fmt.Sprintf("%s-%d", host, os.Getpid())}, nil
}

func (q *Queue) Redis() *redis.Client { return q.rdb }

func (q *Queue) Enqueue(ctx context.Context, j Job) error {
	return q.rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: stream,
		MaxLen: 100_000,
		Approx: true,
		Values: map[string]any{"doc": j.DocumentID, "attempt": j.Attempt},
	}).Err()
}

// Consume blocks, handing jobs to handle until ctx ends. A job is acknowledged
// after handle returns; retries are the handler's responsibility (it re-enqueues).
func (q *Queue) Consume(ctx context.Context, handle func(context.Context, Job)) error {
	lastClaim := time.Time{}
	for ctx.Err() == nil {
		if time.Since(lastClaim) > time.Minute {
			q.reclaim(ctx, handle)
			lastClaim = time.Now()
		}
		res, err := q.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
			Group:    group,
			Consumer: q.consumer,
			Streams:  []string{stream, ">"},
			Count:    1,
			Block:    5 * time.Second,
		}).Result()
		if errors.Is(err, redis.Nil) || errors.Is(err, context.Canceled) {
			continue
		}
		if err != nil {
			slog.Error("queue read", "err", err)
			time.Sleep(time.Second)
			continue
		}
		for _, s := range res {
			for _, msg := range s.Messages {
				q.run(ctx, msg, handle)
			}
		}
	}
	return ctx.Err()
}

// reclaim takes over messages another worker read but never acknowledged
// (for example because it crashed mid-job).
func (q *Queue) reclaim(ctx context.Context, handle func(context.Context, Job)) {
	msgs, _, err := q.rdb.XAutoClaim(ctx, &redis.XAutoClaimArgs{
		Stream: stream, Group: group, Consumer: q.consumer, MinIdle: claimIdle, Start: "0-0", Count: 10,
	}).Result()
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.Warn("queue reclaim", "err", err)
		}
		return
	}
	for _, m := range msgs {
		q.run(ctx, m, handle)
	}
}

func (q *Queue) run(ctx context.Context, msg redis.XMessage, handle func(context.Context, Job)) {
	doc, _ := msg.Values["doc"].(string)
	attempt, _ := strconv.Atoi(fmt.Sprint(msg.Values["attempt"]))
	if doc != "" {
		handle(ctx, Job{DocumentID: doc, Attempt: attempt})
	}
	if err := q.rdb.XAck(context.Background(), stream, group, msg.ID).Err(); err != nil {
		slog.Error("queue ack", "err", err, "id", msg.ID)
	}
	q.rdb.XDel(context.Background(), stream, msg.ID)
}

// Lock takes a short-lived exclusive lock, returning a release func, or ok=false if held elsewhere.
func (q *Queue) Lock(ctx context.Context, name string, ttl time.Duration) (release func(), ok bool, err error) {
	key := "docflow:lock:" + name
	ok, err = q.rdb.SetNX(ctx, key, q.consumer, ttl).Result()
	if err != nil || !ok {
		return func() {}, ok, err
	}
	return func() { q.rdb.Del(context.Background(), key) }, true, nil
}
