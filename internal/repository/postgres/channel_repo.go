package postgres

import (
	"context"
	"fmt"

	"payment-aggregator/internal/domain"

	"github.com/jackc/pgx/v5/pgxpool"
)

type ChannelRepository struct {
	pool *pgxpool.Pool
}

func NewChannelRepository(pool *pgxpool.Pool) *ChannelRepository {
	return &ChannelRepository{pool: pool}
}

const channelSelect = `
	SELECT c.code, c.name, c.enabled, cv.vendor_code, cv.priority, cv.enabled
	FROM channels c
	LEFT JOIN channel_vendors cv ON cv.channel_code = c.code`

// ListChannels returns all channels with their vendors ordered by priority.
func (r *ChannelRepository) ListChannels(ctx context.Context) ([]domain.Channel, error) {
	return r.queryChannels(ctx, channelSelect+` ORDER BY c.code, cv.priority`)
}

// GetChannel returns one channel, or domain.ErrNotFound.
func (r *ChannelRepository) GetChannel(ctx context.Context, code string) (domain.Channel, error) {
	chs, err := r.queryChannels(ctx, channelSelect+` WHERE c.code = $1 ORDER BY cv.priority`, code)
	if err != nil {
		return domain.Channel{}, err
	}
	if len(chs) == 0 {
		return domain.Channel{}, fmt.Errorf("%w: channel %s", domain.ErrNotFound, code)
	}
	return chs[0], nil
}

// SaveChannel inserts or updates a channel and replaces its vendor rows in one
// transaction. The caller validates the channel first (channel.ValidateChannel).
func (r *ChannelRepository) SaveChannel(ctx context.Context, ch domain.Channel) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	const upsert = `
		INSERT INTO channels (code, name, enabled) VALUES ($1, $2, $3)
		ON CONFLICT (code) DO UPDATE SET name = EXCLUDED.name, enabled = EXCLUDED.enabled, updated_at = NOW()`
	if _, err := tx.Exec(ctx, upsert, ch.Code, ch.Name, ch.Enabled); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM channel_vendors WHERE channel_code = $1`, ch.Code); err != nil {
		return err
	}
	const insert = `INSERT INTO channel_vendors (channel_code, vendor_code, priority, enabled) VALUES ($1, $2, $3, $4)`
	for _, v := range ch.Vendors {
		if _, err := tx.Exec(ctx, insert, ch.Code, v.VendorCode, v.Priority, v.Enabled); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// DeleteChannel removes a channel and, through the foreign key, its vendor rows.
// It returns domain.ErrNotFound when the channel does not exist.
func (r *ChannelRepository) DeleteChannel(ctx context.Context, code string) error {
	tag, err := r.pool.Exec(ctx, `DELETE FROM channels WHERE code = $1`, code)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("%w: channel %s", domain.ErrNotFound, code)
	}
	return nil
}

// queryChannels runs a query shaped like channelSelect and groups the joined rows by channel.
func (r *ChannelRepository) queryChannels(ctx context.Context, q string, args ...any) ([]domain.Channel, error) {
	rows, err := r.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []domain.Channel{}
	for rows.Next() {
		var (
			code, name string
			enabled    bool
			vCode      *string
			priority   *int
			vEnabled   *bool
		)
		if err := rows.Scan(&code, &name, &enabled, &vCode, &priority, &vEnabled); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].Code != code {
			out = append(out, domain.Channel{Code: code, Name: name, Enabled: enabled, Vendors: []domain.ChannelVendor{}})
		}
		if vCode != nil && priority != nil && vEnabled != nil {
			last := &out[len(out)-1]
			last.Vendors = append(last.Vendors, domain.ChannelVendor{VendorCode: *vCode, Priority: *priority, Enabled: *vEnabled})
		}
	}
	return out, rows.Err()
}
