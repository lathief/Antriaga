package redisstreams

import (
	"context"
	"errors"
	"time"

	"github.com/lathief/Antriaga/internal/application/ports"
	"github.com/redis/go-redis/v9"
)

// PendingEntries enumerates idle PEL entries for a queue via read-only XPENDING (§29.2).
func (c *Client) PendingEntries(ctx context.Context, queue string, minIdle time.Duration, count int64) ([]ports.PendingEntry, error) {
	if count <= 0 {
		count = 100
	}
	entries, err := c.rdb.XPendingExt(ctx, &redis.XPendingExtArgs{
		Stream: c.StreamKey(queue),
		Group:  c.consumerGroup,
		Idle:   minIdle,
		Start:  "-",
		End:    "+",
		Count:  count,
	}).Result()
	if err != nil {
		if isNoGroupErr(err) {
			if ensureErr := c.EnsureGroup(ctx, queue); ensureErr != nil {
				return nil, ensureErr
			}
			return nil, nil
		}
		return nil, err
	}
	out := make([]ports.PendingEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, ports.PendingEntry{
			StreamID:   e.ID,
			Consumer:   e.Consumer,
			Idle:       e.Idle,
			RetryCount: e.RetryCount,
		})
	}
	return out, nil
}

// ClaimMessage executes XCLAIM with a minimum idle guard and reports whether ownership actually transferred (§29.2).
func (c *Client) ClaimMessage(ctx context.Context, queue, consumer string, minIdle time.Duration, streamID string) (ports.StreamMessage, bool, error) {
	msgs, err := c.rdb.XClaim(ctx, &redis.XClaimArgs{
		Stream:   c.StreamKey(queue),
		Group:    c.consumerGroup,
		Consumer: consumer,
		MinIdle:  minIdle,
		Messages: []string{streamID},
	}).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return ports.StreamMessage{}, false, nil
		}
		if isNoGroupErr(err) {
			_ = c.EnsureGroup(ctx, queue)
			return ports.StreamMessage{}, false, nil
		}
		return ports.StreamMessage{}, false, err
	}
	if len(msgs) == 0 {
		return ports.StreamMessage{}, false, nil
	}
	return ports.StreamMessage{
		Queue:    queue,
		StreamID: msgs[0].ID,
		Values:   msgs[0].Values,
	}, true, nil
}

// ProbeEntry inspects a specific stream entry via XRANGE <stream> <id> <id> COUNT 1 (§29.4).
func (c *Client) ProbeEntry(ctx context.Context, queue, streamID string) (ports.StreamMessage, bool, error) {
	msgs, err := c.rdb.XRangeN(ctx, c.StreamKey(queue), streamID, streamID, 1).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return ports.StreamMessage{}, false, nil
		}
		return ports.StreamMessage{}, false, err
	}
	if len(msgs) == 0 {
		return ports.StreamMessage{}, false, nil
	}
	return ports.StreamMessage{
		Queue:    queue,
		StreamID: msgs[0].ID,
		Values:   msgs[0].Values,
	}, true, nil
}

// ListConsumers returns consumer group membership metadata via XINFO CONSUMERS.
func (c *Client) ListConsumers(ctx context.Context, queue string) ([]ports.ConsumerInfo, error) {
	consumers, err := c.rdb.XInfoConsumers(ctx, c.StreamKey(queue), c.consumerGroup).Result()
	if err != nil {
		if isNoGroupErr(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]ports.ConsumerInfo, 0, len(consumers))
	for _, ci := range consumers {
		out = append(out, ports.ConsumerInfo{
			Name:    ci.Name,
			Pending: ci.Pending,
			Idle:    ci.Idle,
		})
	}
	return out, nil
}

// DeleteConsumer removes an idle consumer with zero pending entries via XGROUP DELCONSUMER.
func (c *Client) DeleteConsumer(ctx context.Context, queue, consumer string) error {
	return c.rdb.XGroupDelConsumer(ctx, c.StreamKey(queue), c.consumerGroup, consumer).Err()
}
