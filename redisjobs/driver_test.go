package redisjobs_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/roadrunner-server/api-plugins/v6/jobs"
	priorityqueue "github.com/roadrunner-server/priority_queue"
	"github.com/roadrunner-server/redis/v6/redisjobs"
	"github.com/stretchr/testify/require"
)

type redisError string

func (e redisError) Error() string { return string(e) }
func (redisError) RedisError()     {}

type stubServer struct {
	redis.UniversalClient
	infoCalls int
	groupErr  error
	stream    string
	group     string
	start     string
}

func (s *stubServer) InfoMap(ctx context.Context, sections ...string) *redis.InfoCmd {
	s.infoCalls++
	cmd := redis.NewInfoCmd(ctx, "info", sections)
	cmd.SetErr(redisError("NOPERM this user has no permissions to run the 'info' command"))
	return cmd
}

func (s *stubServer) XGroupCreateMkStream(ctx context.Context, stream, group, start string) *redis.StatusCmd {
	s.stream, s.group, s.start = stream, group, start
	cmd := redis.NewStatusCmd(ctx, "xgroup", "create", stream, group, start, "mkstream")
	if s.groupErr != nil {
		cmd.SetErr(s.groupErr)
		return cmd
	}
	cmd.SetVal("OK")
	return cmd
}

func TestNewInitializesWithoutServerVersionCheck(t *testing.T) {
	cases := []struct {
		name       string
		groupErr   error
		cfg        redisjobs.Config
		wantStream string
		wantErr    string
	}{
		{
			name:       "creates consumer group without querying server info",
			wantStream: "rr:jobs:{mail}:ready",
		},
		{
			name:       "accepts existing consumer group",
			groupErr:   redisError("BUSYGROUP Consumer Group name already exists"),
			cfg:        redisjobs.Config{Queue: "billing"},
			wantStream: "rr:jobs:{billing}:ready",
		},
		{
			name:       "returns consumer group creation error",
			groupErr:   redisError("WRONGTYPE Operation against a key holding the wrong kind of value"),
			wantStream: "rr:jobs:{mail}:ready",
			wantErr:    "WRONGTYPE",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := &stubServer{groupErr: tc.groupErr}
			d, err := redisjobs.New(t.Context(), srv, slog.Default(), priorityqueue.NewBinHeap[jobs.Job](1), "mail", tc.cfg)
			require.Zero(t, srv.infoCalls)
			require.Equal(t, tc.wantStream, srv.stream)
			require.Equal(t, "roadrunner", srv.group)
			require.Equal(t, "0", srv.start)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, d)
		})
	}
}

func TestRejectUnsupportedPipeline(t *testing.T) {
	cases := []struct {
		name string
		cfg  redisjobs.Config
		want string
	}{
		{name: "ambiguous cluster hash tag", cfg: redisjobs.Config{Queue: "mail{west}"}, want: "braces"},
		{name: "negative prefetch", cfg: redisjobs.Config{Prefetch: -1}, want: "prefetch"},
		{name: "submillisecond visibility timeout", cfg: redisjobs.Config{VisibilityTimeout: time.Microsecond}, want: "visibility_timeout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := &stubServer{}
			_, err := redisjobs.New(t.Context(), srv, slog.Default(), priorityqueue.NewBinHeap[jobs.Job](1), "mail", tc.cfg)
			require.ErrorContains(t, err, tc.want)
			require.Zero(t, srv.infoCalls)
			require.Empty(t, srv.stream)
		})
	}
}
