package redisstreams

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/redis/go-redis/v9"
)

// Config configures the Redis Streams adapter (§8.1, §8.3).
type Config struct {
	Addr          string
	Password      string
	DB            int
	ConsumerGroup string
	StreamPrefix  string
}

// Client implements ports.StreamPublisher and ports.StreamConsumer using go-redis/v9 (§8).
type Client struct {
	rdb           *redis.Client
	consumerGroup string
	streamPrefix  string
}

// New creates a new Redis Streams adapter. Call Close when shutting down.
func New(cfg Config) *Client {
	prefix := cfg.StreamPrefix
	if prefix == "" {
		prefix = "antriaga:queue:"
	}
	group := cfg.ConsumerGroup
	if group == "" {
		group = "antriaga-workers"
	}
	rdb := redis.NewClient(&redis.Options{
		Addr:     cfg.Addr,
		Password: cfg.Password,
		DB:       cfg.DB,
	})
	return &Client{
		rdb:           rdb,
		consumerGroup: group,
		streamPrefix:  prefix,
	}
}

// NewFromUniversal wraps an existing *redis.Client (useful for tests).
func NewFromClient(rdb *redis.Client, consumerGroup, streamPrefix string) *Client {
	if streamPrefix == "" {
		streamPrefix = "antriaga:queue:"
	}
	if consumerGroup == "" {
		consumerGroup = "antriaga-workers"
	}
	return &Client{
		rdb:           rdb,
		consumerGroup: consumerGroup,
		streamPrefix:  streamPrefix,
	}
}

// Close closes the underlying Redis connection pool.
func (c *Client) Close() error {
	return c.rdb.Close()
}

// Ping verifies Redis connectivity.
func (c *Client) Ping(ctx context.Context) error {
	return c.rdb.Ping(ctx).Err()
}

// StreamKey returns the full Redis Stream key for a logical queue name (§8.1).
func (c *Client) StreamKey(queue string) string {
	return c.streamPrefix + queue
}

// QueueFromStreamKey strips the configured prefix to recover the logical queue name.
func (c *Client) QueueFromStreamKey(streamKey string) string {
	return strings.TrimPrefix(streamKey, c.streamPrefix)
}

// EnsureGroup runs XGROUP CREATE <stream> <group> 0 MKSTREAM, treating BUSYGROUP as ready without resetting cursor (§8.3).
func (c *Client) EnsureGroup(ctx context.Context, queue string) error {
	err := c.rdb.XGroupCreateMkStream(ctx, c.StreamKey(queue), c.consumerGroup, "0").Err()
	if err != nil && !isBusyGroupErr(err) {
		return err
	}
	return nil
}

// EnsureGroups ensures consumer groups exist for every configured queue (§8.3).
func (c *Client) EnsureGroups(ctx context.Context, queues []string) error {
	for _, q := range queues {
		if err := c.EnsureGroup(ctx, q); err != nil {
			return fmt.Errorf("ensure group for queue %q: %w", q, err)
		}
	}
	return nil
}

// Publish writes the 5-field v1 envelope to Redis via XADD (§8.2, §8.3).
func (c *Client) Publish(ctx context.Context, queue string, envelope ports.StreamEnvelope) (string, error) {
	envelope.Queue = queue
	if envelope.SchemaVersion == 0 {
		envelope.SchemaVersion = ports.StreamSchemaVersionV1
	}
	fields, err := envelope.Encode()
	if err != nil {
		return "", err
	}
	return c.rdb.XAdd(ctx, &redis.XAddArgs{
		Stream: c.StreamKey(queue),
		ID:     "*",
		Values: fields,
	}).Result()
}

// ReadGroup reads up to count undelivered messages (>) across queues using XREADGROUP.
// On runtime NOGROUP error, it recreates missing consumer groups from "0" (handling BUSYGROUP safely) and retries once (§8.3).
func (c *Client) ReadGroup(ctx context.Context, consumer string, queues []string, count int64, block time.Duration) ([]ports.StreamMessage, error) {
	if len(queues) == 0 || count <= 0 {
		return nil, nil
	}

	streams, err := c.readGroupOnce(ctx, consumer, queues, count, block)
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, nil
		}
		if isNoGroupErr(err) {
			if ensureErr := c.EnsureGroups(ctx, queues); ensureErr != nil {
				return nil, fmt.Errorf("recover NOGROUP: %w", ensureErr)
			}
			// Retry once with short non-blocking read to immediately pick up existing messages from "0".
			streams, err = c.readGroupOnce(ctx, consumer, queues, count, block)
			if err != nil {
				if errors.Is(err, redis.Nil) {
					return nil, nil
				}
				return nil, err
			}
		} else {
			return nil, err
		}
	}

	out := make([]ports.StreamMessage, 0)
	for _, s := range streams {
		q := c.QueueFromStreamKey(s.Stream)
		for _, msg := range s.Messages {
			out = append(out, ports.StreamMessage{
				Queue:    q,
				StreamID: msg.ID,
				Values:   msg.Values,
			})
		}
	}
	return out, nil
}

func (c *Client) readGroupOnce(ctx context.Context, consumer string, queues []string, count int64, block time.Duration) ([]redis.XStream, error) {
	args := make([]string, 0, len(queues)*2)
	for _, q := range queues {
		args = append(args, c.StreamKey(q))
	}
	for range queues {
		args = append(args, ">")
	}
	return c.rdb.XReadGroup(ctx, &redis.XReadGroupArgs{
		Group:    c.consumerGroup,
		Consumer: consumer,
		Streams:  args,
		Count:    count,
		Block:    block,
	}).Result()
}

// Ack acknowledges a processed or proven-stale Redis Stream entry (§8.4).
func (c *Client) Ack(ctx context.Context, queue, streamID string) error {
	return c.rdb.XAck(ctx, c.StreamKey(queue), c.consumerGroup, streamID).Err()
}

// StreamLen returns XLEN for queue depth metrics (§16.10).
func (c *Client) StreamLen(ctx context.Context, queue string) (int64, error) {
	return c.rdb.XLen(ctx, c.StreamKey(queue)).Result()
}

func isBusyGroupErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "BUSYGROUP")
}

func isNoGroupErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "NOGROUP")
}
