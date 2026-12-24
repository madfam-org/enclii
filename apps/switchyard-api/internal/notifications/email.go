package notifications

import (
	"context"
	_ "embed"
	"fmt"
	"html"
	"strings"
	"time"

	"github.com/madfam-org/enclii/apps/switchyard-api/internal/resend"
	"github.com/sirupsen/logrus"
)

// EmailService handles transactional email delivery via Resend.
type EmailService struct {
	logger    *logrus.Logger
	client    *resend.Client
	fromEmail string
	fromName  string
	replyTo   string
	baseURL   string
	enabled   bool
}

// EmailConfig holds email service configuration.
type EmailConfig struct {
	APIKey    string // RESEND_API_KEY
	FromEmail string // EMAIL_FROM_ADDRESS (default: noreply@enclii.dev)
	FromName  string // EMAIL_FROM_NAME (default: Enclii)
	ReplyTo   string // Reply-To on every email (default: support@madfam.io, ruling R101)
	BaseURL   string // APP_BASE_URL (e.g., https://app.enclii.dev)
}

// MessageClass answers ruling R101's question (2026-10-04): should a person be
// able to reply? Either way the mail leaves from the no-reply sender with a
// Reply-To on a human inbox, because noreply@enclii.dev has no mailbox behind
// it and a reply to it would bounce.
type MessageClass string

const (
	// MessageSystem is a code, a link, an alert or a notice. It also carries
	// Auto-Submitted: auto-generated and a closing line saying a reply still
	// reaches a person.
	MessageSystem MessageClass = "system"
	// MessageConversation opens a conversation (welcome). Same Reply-To, no
	// Auto-Submitted header and no automated-mail line.
	MessageConversation MessageClass = "conversation"
)

// AutomatedNotice closes every system message. The Reply-To is what makes it
// true.
const AutomatedNotice = "This message is automated; if you reply, a person will answer."

// stream is the Resend tag that keeps transactional and conversational
// reputation separable (R101 supporting rule 3).
func (c MessageClass) stream() string {
	if c == MessageConversation {
		return "conversational"
	}
	return "transactional"
}

// NewEmailService creates a new email service.
func NewEmailService(cfg EmailConfig, logger *logrus.Logger) *EmailService {
	client := resend.NewClient(resend.Config{APIKey: cfg.APIKey})
	enabled := client.Configured()

	if !enabled {
		logger.Warn("Email service not configured - emails will be logged only. Set RESEND_API_KEY to enable.")
	}

	return &EmailService{
		logger:    logger,
		client:    client,
		fromEmail: withDefault(cfg.FromEmail, "noreply@enclii.dev"),
		fromName:  withDefault(cfg.FromName, "Enclii"),
		replyTo:   withDefault(cfg.ReplyTo, "support@madfam.io"),
		baseURL:   withDefault(cfg.BaseURL, "https://app.enclii.dev"),
		enabled:   enabled,
	}
}

func withDefault(val, def string) string {
	if val == "" {
		return def
	}
	return val
}

// ResendClient exposes the underlying Resend API client for provider adapters.
func (s *EmailService) ResendClient() *resend.Client {
	if s == nil {
		return nil
	}
	return s.client
}

// TeamInvitationData contains data for team invitation emails.
type TeamInvitationData struct {
	InviteeEmail    string
	TeamName        string
	TeamSlug        string
	InviterName     string
	InviterEmail    string
	Role            string
	InvitationToken string
	ExpiresAt       time.Time
}

// wordmarkHTML is the Enclii wordmark as coloured characters, generated from
// the CLI's art (run `go generate ./internal/asciiart` in packages/cli).
//
//go:embed wordmark.generated.html
var wordmarkHTML string

// invitationHTML is the team invitation in Enclii's visual language
// (DESIGN.md): the day scheme, one monospace family, square and flat. Styles
// are written on each element because mail clients drop stylesheets.
const invitationHTML = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light">
</head>
<body style="margin:0;padding:0;background:#f2f7f4;">
<div style="max-width:544px;margin:0 auto;padding:24px 20px;background:#f2f7f4;color:#0b1a14;font-family:ui-monospace,Menlo,Consolas,monospace;font-size:16px;line-height:1.6;">
%s
<h1 style="margin:24px 0 12px;font-size:24px;line-height:1.2;font-weight:700;">You're invited to join %s</h1>
<p style="margin:0 0 16px;">Hi,</p>
<p style="margin:0 0 16px;"><strong>%s</strong> (%s) has invited you to join the <strong>%s</strong> team on Enclii as a <strong>%s</strong>.</p>
<p style="margin:0 0 16px;">Click the button below to accept this invitation:</p>
<p style="margin:0 0 24px;"><a href="%s" style="display:inline-block;padding:12px 24px;background:#00794f;color:#f2f7f4;font-weight:700;text-decoration:none;">Accept Invitation</a></p>
<p style="margin:0 0 8px;">Or copy and paste this link into your browser:</p>
<p style="margin:0 0 16px;padding:12px 16px;border:1px solid #c3d3ca;background:#e5efe9;word-break:break-all;"><a href="%s" style="color:#0b1a14;text-decoration:none;">%s</a></p>
<p style="margin:0 0 16px;">This invitation expires on %s.</p>
<div style="margin-top:32px;padding-top:16px;border-top:1px dashed #c3d3ca;color:#41534a;font-size:13px;">
<p style="margin:0 0 8px;">If you weren't expecting this invitation, you can safely ignore this email.</p>
<p style="margin:0 0 8px;">%s</p>
<p style="margin:0;">&copy; Enclii - Self-hosted DevOps Platform</p>
</div>
</div>
</body>
</html>
`

// SendTeamInvitation sends a team invitation email.
func (s *EmailService) SendTeamInvitation(ctx context.Context, data TeamInvitationData) error {
	inviteURL := fmt.Sprintf("%s/invitations/accept?token=%s", s.baseURL, data.InvitationToken)

	subject := fmt.Sprintf("You've been invited to join %s on Enclii", data.TeamName)

	// The names are people's own text, so they are escaped for HTML.
	team, inviter := html.EscapeString(data.TeamName), html.EscapeString(data.InviterName)
	inviterEmail, role := html.EscapeString(data.InviterEmail), html.EscapeString(data.Role)
	link := html.EscapeString(inviteURL)
	htmlBody := fmt.Sprintf(invitationHTML,
		wordmarkHTML,
		team,
		inviter, inviterEmail, team, role,
		link, link, link,
		data.ExpiresAt.Format("January 2, 2006 at 3:04 PM UTC"),
		AutomatedNotice,
	)

	textBody := fmt.Sprintf(`You're invited to join %s on Enclii

Hi,

%s (%s) has invited you to join the %s team on Enclii as a %s.

Accept your invitation by visiting:
%s

This invitation expires on %s.

If you weren't expecting this invitation, you can safely ignore this email.
`,
		data.TeamName,
		data.InviterName, data.InviterEmail, data.TeamName, data.Role,
		inviteURL,
		data.ExpiresAt.Format("January 2, 2006 at 3:04 PM UTC"),
	)

	return s.send(ctx, data.InviteeEmail, subject, htmlBody, textBody, MessageSystem)
}

// resendEmail represents the Resend API email payload (used in tests).
type resendEmail struct {
	From    string            `json:"from"`
	To      []string          `json:"to"`
	Subject string            `json:"subject"`
	HTML    string            `json:"html,omitempty"`
	Text    string            `json:"text,omitempty"`
	ReplyTo string            `json:"reply_to,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	Tags    []resend.Tag      `json:"tags,omitempty"`
}

func (s *EmailService) send(ctx context.Context, to, subject, htmlBody, textBody string, class MessageClass) error {
	logger := s.logger.WithFields(logrus.Fields{
		"to":      to,
		"subject": subject,
	})

	if !s.enabled {
		logger.Info("Email would be sent (email service not configured)")
		logger.WithField("text_body", textBody).Debug("Email content")
		return nil
	}

	req := resend.SendEmailRequest{
		From:    fmt.Sprintf("%s <%s>", s.fromName, s.fromEmail),
		To:      []string{to},
		Subject: subject,
		HTML:    htmlBody,
		Text:    textBody,
		Tags: []resend.Tag{
			{Name: "source_app", Value: "enclii"},
			{Name: "stream", Value: class.stream()},
		},
	}
	// Ruling R101: a reply to the no-reply sender reaches a person.
	if s.replyTo != "" && !strings.EqualFold(s.replyTo, s.fromEmail) {
		req.ReplyTo = s.replyTo
	}
	if class == MessageSystem {
		// RFC 3834: keeps out-of-office robots from answering a notice.
		req.Headers = map[string]string{"Auto-Submitted": "auto-generated"}
		if req.Text != "" && !strings.Contains(req.Text, AutomatedNotice) {
			req.Text = strings.TrimRight(req.Text, "\n") + "\n\n" + AutomatedNotice + "\n"
		}
	}
	_, err := s.client.SendEmail(ctx, req)
	if err != nil {
		logger.WithError(err).Error("Failed to send email")
		return fmt.Errorf("failed to send email: %w", err)
	}

	logger.Info("Email sent successfully")
	return nil
}

// IsEnabled returns whether email sending is configured.
func (s *EmailService) IsEnabled() bool {
	return s.enabled
}

// FromEmail returns the configured sender address.
func (s *EmailService) FromEmail() string {
	if s == nil {
		return ""
	}
	return s.fromEmail
}

// ReplyTo returns the configured Reply-To address.
func (s *EmailService) ReplyTo() string {
	if s == nil {
		return ""
	}
	return s.replyTo
}

// FromName returns the configured sender display name.
func (s *EmailService) FromName() string {
	if s == nil {
		return ""
	}
	return s.fromName
}

// SendGeneric sends a plain-text transactional email (a system message: it
// gets the Auto-Submitted header and the automated-mail line).
func (s *EmailService) SendGeneric(ctx context.Context, to, subject, body string) error {
	if to == "" {
		s.logger.WithField("subject", subject).
			Info("SendGeneric: no recipient, logging only")
		return nil
	}
	return s.send(ctx, to, subject, "", body, MessageSystem)
}

// SendConversation sends a plain-text message that invites a reply (welcome).
// The Reply-To still applies; the automated-mail extras do not.
func (s *EmailService) SendConversation(ctx context.Context, to, subject, body string) error {
	if to == "" {
		s.logger.WithField("subject", subject).
			Info("SendConversation: no recipient, logging only")
		return nil
	}
	return s.send(ctx, to, subject, "", body, MessageConversation)
}
