package alerts

import (
	"context"
	"errors"
	"log/slog"
	"time"
	_ "time/tzdata"

	"github.com/jackc/pgx/v5"
)

const recoveryInterval = time.Minute

// Run listens on a dedicated connection. A lost connection restarts the listener and
// forces a recovery scan, so notifications sent while it was down are recoverable.
func (s Service) Run(ctx context.Context, url string) error {
	config, err := pgx.ParseConfig(url)
	if err != nil || url == "" {
		return errors.New("valid database connection URL is required for the alert worker")
	}
	zone, err := time.LoadLocation("Asia/Colombo")
	if err != nil {
		return err
	}
	for ctx.Err() == nil {
		if err := s.listen(ctx, config, zone); err != nil && ctx.Err() == nil {
			slog.Warn("alert worker retrying after a database failure")
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
		}
	}
	return nil
}

func (s Service) listen(ctx context.Context, config *pgx.ConnConfig, zone *time.Location) error {
	start, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := pgx.ConnectConfig(start, config)
	if err != nil {
		return err
	}
	defer conn.Close(context.Background())
	var schema string
	if err := conn.QueryRow(start, "SELECT current_schema()").Scan(&schema); err != nil {
		return err
	}
	if _, err := conn.Exec(start, "LISTEN superpos_alerts"); err != nil {
		return err
	}
	var lastHeartbeat time.Time
	for ctx.Err() == nil {
		// Choose the deadline before scanning so a scan crossing midnight is followed
		// immediately by another scan. The scan itself uses database time.
		now := time.Now().In(zone)
		midnight := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, zone)
		next := minTime(now.Add(recoveryInterval), midnight)
		scan, stop := context.WithTimeout(ctx, 30*time.Second)
		err := s.Scan(scan, time.Time{})
		stop()
		if err != nil {
			return err
		}
		if time.Since(lastHeartbeat) >= recoveryInterval {
			slog.Info("alert scan complete")
			lastHeartbeat = time.Now()
		}
		for {
			wait, stop := context.WithDeadline(ctx, next)
			event, err := conn.WaitForNotification(wait)
			stop()
			if errors.Is(err, context.DeadlineExceeded) {
				break
			}
			if err != nil {
				return err
			}
			if event.Payload == schema {
				break
			}
		}
	}
	return nil
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
