package digest

import (
	"bufio"
	"context"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSMTP is just enough of a server to accept one message. It keeps the raw
// DATA payload so a test can assert on the real MIME structure.
type fakeSMTP struct {
	listener net.Listener
	messages chan string
}

func newFakeSMTP(t *testing.T) *fakeSMTP {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	server := &fakeSMTP{listener: listener, messages: make(chan string, 4)}
	go server.serve()
	t.Cleanup(func() { listener.Close() })

	return server
}

func (s *fakeSMTP) port() int {
	return s.listener.Addr().(*net.TCPAddr).Port
}

func (s *fakeSMTP) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *fakeSMTP) handle(conn net.Conn) {
	defer conn.Close()

	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)

	say := func(line string) {
		writer.WriteString(line + "\r\n")
		writer.Flush()
	}

	say("220 fake ESMTP ready")

	var (
		data     bool
		payload  strings.Builder
		accepted bool
	)

	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}

		if data {
			if strings.TrimRight(line, "\r\n") == "." {
				data = false
				select {
				case s.messages <- payload.String():
				default:
				}
				payload.Reset()
				say("250 2.0.0 queued")
				continue
			}
			payload.WriteString(line)
			continue
		}

		switch cmd := strings.ToUpper(strings.TrimSpace(line)); {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			writer.WriteString("250-fake\r\n250-SIZE 10485760\r\n250 OK\r\n")
			writer.Flush()
		case strings.HasPrefix(cmd, "MAIL FROM"), strings.HasPrefix(cmd, "RCPT TO"):
			accepted = true
			say("250 2.1.0 ok")
		case cmd == "DATA":
			if !accepted {
				say("554 5.5.1 no sender")
				continue
			}
			say("354 end with <CRLF>.<CRLF>")
			data = true
		case cmd == "RSET":
			say("250 2.0.0 ok")
		case cmd == "QUIT":
			say("221 2.0.0 bye")
			return
		default:
			say("250 2.0.0 ok")
		}
	}
}

func TestNewMailerValidatesTransport(t *testing.T) {
	valid := SMTP{Host: "smtp.example.com", Port: 25, TLS: TLSNone, From: "a@example.com", To: []string{"b@example.com"}}

	_, err := NewMailer(valid)
	require.NoError(t, err)

	cases := []struct {
		name   string
		mutate func(*SMTP)
	}{
		{"no host", func(c *SMTP) { c.Host = "" }},
		{"bad port", func(c *SMTP) { c.Port = 0 }},
		{"bad tls", func(c *SMTP) { c.TLS = "whatever" }},
		{"no from", func(c *SMTP) { c.From = "" }},
		{"no recipients", func(c *SMTP) { c.To = nil }},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			cfg := valid
			tt.mutate(&cfg)
			_, err := NewMailer(cfg)
			require.Error(t, err)
		})
	}
}

func TestSendDeliversMultipartMessage(t *testing.T) {
	server := newFakeSMTP(t)

	mailer, err := NewMailer(SMTP{
		Host:    "127.0.0.1",
		Port:    server.port(),
		TLS:     TLSNone,
		From:    "shirase@example.com",
		To:      []string{"admin@example.com"},
		Timeout: 5 * time.Second,
	})
	require.NoError(t, err)

	err = mailer.Send(context.Background(), "[shirase] обновления", "<p>hello</p>", "hello")
	require.NoError(t, err)

	select {
	case raw := <-server.messages:
		assert.Contains(t, raw, "Content-Type: multipart/alternative")
		assert.Contains(t, raw, "<p>hello</p>")
		assert.Contains(t, raw, "hello")
		assert.Contains(t, strings.ToLower(raw), "subject:")
	case <-time.After(5 * time.Second):
		t.Fatal("the server never received the message")
	}
}

func TestSendFailsWhenServerIsDown(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := listener.Addr().(*net.TCPAddr).Port
	require.NoError(t, listener.Close())

	mailer, err := NewMailer(SMTP{
		Host:    "127.0.0.1",
		Port:    port,
		TLS:     TLSNone,
		From:    "shirase@example.com",
		To:      []string{"admin@example.com"},
		Timeout: 2 * time.Second,
	})
	require.NoError(t, err)

	err = mailer.Send(context.Background(), "subject", "<p>x</p>", "x")
	require.Error(t, err, "a failed delivery must surface, so events stay pending")
}

func TestParseRecipients(t *testing.T) {
	assert.Equal(t, []string{"a@x", "b@x"}, ParseRecipients(" a@x , b@x , "))
	assert.Empty(t, ParseRecipients("  "))
	assert.Equal(t, []string{"solo@x"}, ParseRecipients("solo@x"))
}

func TestServerPortIsUsable(t *testing.T) {
	server := newFakeSMTP(t)
	_, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(server.port()), time.Second)
	require.NoError(t, err)
}
