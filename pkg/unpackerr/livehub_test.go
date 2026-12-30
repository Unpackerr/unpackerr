package unpackerr

import (
	"encoding/json"
	"testing"
	"time"
)

func TestStatsUnchangedWithStarrQueues(t *testing.T) {
	t.Parallel()

	prev := Stats{Waiting: 1, StarrQueues: []StarrQueueStat{{Name: "A", Queued: 2}}}
	same := prev
	same.StarrQueues = []StarrQueueStat{{Name: "A", Queued: 2}}

	if !statsUnchanged(prev, true, &same) {
		t.Fatal("equal stats should skip")
	}

	same.StarrQueues[0].Queued = 3
	if statsUnchanged(prev, true, &same) {
		t.Fatal("queued change should send")
	}
}

func TestLiveHubCoalescesQueue(t *testing.T) {
	t.Parallel()

	hub := newLiveHub()
	client := &liveClient{
		topics: map[string]struct{}{topicQueue: {}},
		info:   authInfo{Permissions: []string{PermReadSystemQueue, PermReadSystemStats}},
		send:   make(chan []byte, 8),
	}
	hub.clients[client] = struct{}{}

	hub.notify(topicQueue, &queueFrame{
		Stats: &Stats{HookFail: 1},
		Items: []QueueItem{{ID: "a"}},
	})
	hub.notify(topicQueue, &queueFrame{
		Stats: &Stats{HookFail: 2},
		Items: []QueueItem{{ID: "b"}},
	})
	hub.flushQueue()

	if len(client.send) != 1 {
		t.Fatalf("queue frames %d", len(client.send))
	}

	got := decodeQueue(t, <-client.send)
	if got.Stats == nil || got.Stats.HookFail != 2 {
		t.Fatalf("stats %+v", got.Stats)
	}

	if len(got.Items) != 1 || got.Items[0].ID != "b" {
		t.Fatalf("items %+v", got.Items)
	}

	hub.flushQueue()

	if len(client.send) != 0 {
		t.Fatal("second flush should be idle")
	}
}

func TestLiveHubFlushStatsOnChange(t *testing.T) {
	t.Parallel()

	fail := uint(4)
	hub := newLiveHub()
	hub.statsFn = func() *Stats { return &Stats{HookFail: fail} }
	client := &liveClient{
		topics: map[string]struct{}{topicQueue: {}},
		info:   authInfo{Permissions: []string{PermReadSystemQueue, PermReadSystemStats}},
		send:   make(chan []byte, 8),
	}
	hub.clients[client] = struct{}{}

	hub.flushStats()

	first := decodeQueue(t, <-client.send)
	if first.Stats == nil || first.Stats.HookFail != 4 || first.Items != nil {
		t.Fatalf("first stats %+v items %v", first.Stats, first.Items)
	}

	hub.flushStats()

	if len(client.send) != 0 {
		t.Fatal("unchanged stats should not send")
	}

	fail = 5

	hub.flushStats()

	second := decodeQueue(t, <-client.send)
	if second.Stats == nil || second.Stats.HookFail != 5 {
		t.Fatalf("updated %+v", second.Stats)
	}
}

func TestLiveHubFlushStatsNeedsQueueSub(t *testing.T) {
	t.Parallel()

	hub := newLiveHub()
	hub.statsFn = func() *Stats { return &Stats{HookFail: 1} }
	client := &liveClient{
		topics: map[string]struct{}{topicLogs: {}},
		send:   make(chan []byte, 8),
	}
	hub.clients[client] = struct{}{}
	hub.flushStats()

	if len(client.send) != 0 {
		t.Fatal("stats flush requires a queue subscription")
	}
}

func TestQueueFramesHideStatsWithoutPermission(t *testing.T) {
	t.Parallel()

	hub := newLiveHub()
	hub.statsFn = func() *Stats { return &Stats{HookFail: 2} }

	newClient := func(perms ...string) *liveClient {
		client := &liveClient{
			topics: map[string]struct{}{topicQueue: {}},
			send:   make(chan []byte, 8),
			info:   authInfo{Permissions: perms},
		}
		hub.clients[client] = struct{}{}

		return client
	}

	limited := newClient(PermReadSystemQueue)
	full := newClient(PermReadSystemQueue, PermReadSystemStats)
	admin := newClient(PermAll)

	hub.notify(topicQueue, &queueFrame{Stats: &Stats{HookFail: 1}, Items: []QueueItem{{ID: "a"}}})
	hub.flushQueue()

	if got := decodeQueue(t, <-limited.send); got.Stats != nil || len(got.Items) != 1 {
		t.Fatalf("limited frame %+v", got)
	}

	for _, client := range []*liveClient{full, admin} {
		if got := decodeQueue(t, <-client.send); got.Stats == nil || len(got.Items) != 1 {
			t.Fatalf("full frame %+v", got)
		}
	}

	hub.flushStats()

	if len(limited.send) != 0 {
		t.Fatal("stats-only frame sent without system:stats:read")
	}

	if len(full.send) != 1 || len(admin.send) != 1 {
		t.Fatal("stats-only frame missing")
	}
}

func TestSubscribeMatchesRESTPermissions(t *testing.T) {
	t.Parallel()

	unpack := New()
	subscribe := func(topic string, perms ...string) (*liveClient, wsFrame, []byte) {
		client := &liveClient{send: make(chan []byte, 8), info: authInfo{Permissions: perms}}
		unpack.handleSub(client, clientOp{Op: "sub", Topics: []string{topic}})

		if len(client.send) == 0 {
			return client, wsFrame{}, nil
		}

		var frame wsFrame

		raw := <-client.send
		if err := json.Unmarshal(raw, &frame); err != nil {
			t.Fatal(err)
		}

		return client, frame, raw
	}

	client, frame, _ := subscribe(topicErrors, PermReadSystemInfo)
	if frame.Type != "denied" || client.wants(topicErrors, "") {
		t.Fatalf("errors without system:logs:read: %+v", frame)
	}

	client, frame, _ = subscribe(topicErrors, PermReadSystemLogs)
	if frame.Type == "denied" || !client.wants(topicErrors, "") {
		t.Fatalf("errors with system:logs:read: %+v", frame)
	}

	_, _, raw := subscribe(topicQueue, PermReadSystemQueue)
	if got := decodeQueue(t, raw); got.Stats != nil || got.Items == nil {
		t.Fatalf("queue snapshot without system:stats:read: %+v", got)
	}

	_, _, raw = subscribe(topicQueue, PermReadSystemQueue, PermReadSystemStats)
	if got := decodeQueue(t, raw); got.Stats == nil {
		t.Fatal("queue snapshot with system:stats:read has no stats")
	}
}

func decodeQueue(t *testing.T, raw []byte) queueFrame {
	t.Helper()

	var frame wsFrame
	if err := json.Unmarshal(raw, &frame); err != nil {
		t.Fatal(err)
	}

	body, err := json.Marshal(frame.Payload)
	if err != nil {
		t.Fatal(err)
	}

	var got queueFrame
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}

	return got
}

func TestWSOriginPatternsEmptyIsSameOrigin(t *testing.T) {
	t.Parallel()

	unpack := New()
	if unpack.wsOriginPatterns() != nil {
		t.Fatal("empty origins must keep the library same-origin default")
	}

	unpack.Webserver.WSOrigins = StringSlice{"", " localhost:5173 "}

	got := unpack.wsOriginPatterns()
	if len(got) != 1 || got[0] != "localhost:5173" {
		t.Fatalf("trimmed origins %q", got)
	}
}

func TestLiveHubRunStops(t *testing.T) {
	t.Parallel()

	hub := newLiveHub()
	done := make(chan struct{})

	go func() {
		hub.run()
		close(done)
	}()

	hub.shutdown()
	hub.shutdown()

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("run did not stop")
	}
}
