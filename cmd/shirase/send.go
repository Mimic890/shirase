package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/Mimic890/shirase/internal/digest"
)

// pendingLimit is how many events one digest considers. The real cap is on
// titles, so the buffer has to be larger than the number of titles allowed.
const pendingLimit = 1000

// digestOptions controls one digest run.
type digestOptions struct {
	send     bool
	savePath string
}

// digest renders pending events and, when send is true, delivers them.
//
// Events are marked delivered only after the server accepted the message, and
// only the events that actually made it into the email.
func (a *app) digest(ctx context.Context, opts digestOptions) error {
	events, err := a.store.PendingEvents(ctx, pendingLimit)
	if err != nil {
		return err
	}
	if len(events) == 0 {
		fmt.Println("digest: nothing to send")
		return nil
	}

	news := make([]digest.News, 0, len(events))
	for _, event := range events {
		var item digest.News
		if err := json.Unmarshal(event.Payload, &item); err != nil {
			a.log.Warn("skipping unreadable event", "event", event.ID, "error", err)
			continue
		}
		item.EventID = event.ID
		news = append(news, item)
	}
	if len(news) == 0 {
		fmt.Println("digest: nothing readable to send")
		return nil
	}

	message, err := digest.Render(news, digest.Options{
		Locale:               a.cfg.Digest.Locale,
		SubjectPrefix:        a.cfg.Digest.SubjectPrefix,
		BaseURL:              a.cfg.Digest.BaseURL,
		IncludeAnnouncements: a.cfg.Digest.IncludeAnnouncements,
		MaxTitles:            a.cfg.Digest.MaxTitles,
		Now:                  time.Now(),
	})
	if err != nil {
		return err
	}

	if opts.savePath != "" {
		if err := os.WriteFile(opts.savePath, []byte(message.HTML), 0o600); err != nil {
			return fmt.Errorf("digest: write %s: %w", opts.savePath, err)
		}
		fmt.Printf("digest: rendered html written to %s\n", opts.savePath)
	}

	if !opts.send {
		fmt.Printf("digest: %d events in %d titles would be sent to %v\n",
			len(message.IncludedIDs), len(message.Groups), a.cfg.Mail.To)
		fmt.Printf("digest: subject %q\n", message.Subject)
		return nil
	}

	mailer, err := digest.NewMailer(digest.SMTP{
		Host:     a.cfg.Mail.Host,
		Port:     a.cfg.Mail.Port,
		TLS:      a.cfg.Mail.TLS,
		Username: a.cfg.Mail.Username,
		Password: a.cfg.Mail.Password,
		From:     a.cfg.Mail.From,
		To:       a.cfg.Mail.To,
		Timeout:  a.cfg.Jellyfin.Timeout.Std(),
	})
	if err != nil {
		return err
	}

	if err := mailer.Send(ctx, message.Subject, message.HTML, message.Text); err != nil {
		return fmt.Errorf("digest: %w", err)
	}

	if err := a.store.MarkNotified(ctx, message.IncludedIDs); err != nil {
		return err
	}

	a.log.Info("digest sent",
		"titles", len(message.Groups),
		"events", len(message.IncludedIDs),
		"recipients", a.cfg.Mail.To,
	)
	fmt.Printf("digest: sent %d events in %d titles to %v\n",
		len(message.IncludedIDs), len(message.Groups), a.cfg.Mail.To)
	return nil
}
