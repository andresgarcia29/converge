package index

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/divergedev/converge/pkg/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	pgNotifyChannel        = "converge_run_events"
	pgMissionNotifyChannel = "converge_mission_events"
)

// MemoryBroker implements StreamBroker and MissionStreamBroker in-process with backlog replay.
type MemoryBroker struct {
	store RunIndex

	mu          sync.RWMutex
	subs        map[string]map[uint64]chan RunEvent
	missionSubs map[string]map[uint64]chan MissionMessageRecord
	next        uint64
}

// NewMemoryBroker returns a MemoryBroker optionally backed by store for afterSeq replay.
func NewMemoryBroker(store RunIndex) *MemoryBroker {
	return &MemoryBroker{
		store:       store,
		subs:        make(map[string]map[uint64]chan RunEvent),
		missionSubs: make(map[string]map[uint64]chan MissionMessageRecord),
	}
}

// Publish fans out ev to all active subscribers of workflowID.
func (b *MemoryBroker) Publish(_ context.Context, workflowID string, ev RunEvent) error {
	workflowID = strings.TrimSpace(workflowID)
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, ch := range b.subs[workflowID] {
		select {
		case ch <- cloneRunEvent(ev):
		default:
			// Drop slow subscriber event instead of blocking publishers; callers catch up via afterSeq.
		}
	}
	return nil
}

// Subscribe replays any persisted events > afterSeq from store and streams live events until cancelled.
func (b *MemoryBroker) Subscribe(ctx context.Context, workflowID string, afterSeq int64) (<-chan RunEvent, func(), error) {
	workflowID = strings.TrimSpace(workflowID)
	out := make(chan RunEvent, 64)
	subCh := make(chan RunEvent, 64)

	b.mu.Lock()
	b.next++
	id := b.next
	if b.subs[workflowID] == nil {
		b.subs[workflowID] = make(map[uint64]chan RunEvent)
	}
	b.subs[workflowID][id] = subCh
	b.mu.Unlock()

	cancelCtx, cancel := context.WithCancel(ctx)
	var once sync.Once
	unsub := func() {
		once.Do(func() {
			cancel()
			b.mu.Lock()
			if m := b.subs[workflowID]; m != nil {
				delete(m, id)
				if len(m) == 0 {
					delete(b.subs, workflowID)
				}
			}
			b.mu.Unlock()
		})
	}

	go func() {
		defer close(out)
		cursor := afterSeq
		if b.store != nil {
			if backlog, err := b.store.ListRunEvents(cancelCtx, auth.ReadScope{GlobalRead: true}, workflowID, cursor, 500); err == nil {
				for _, ev := range backlog {
					if ev.Seq <= cursor {
						continue
					}
					select {
					case out <- cloneRunEvent(ev):
						cursor = ev.Seq
					case <-cancelCtx.Done():
						return
					}
				}
			}
		}
		for {
			select {
			case <-cancelCtx.Done():
				return
			case ev := <-subCh:
				if ev.Seq > 0 && ev.Seq <= cursor {
					continue
				}
				if ev.Seq > cursor {
					cursor = ev.Seq
				}
				select {
				case out <- cloneRunEvent(ev):
				case <-cancelCtx.Done():
					return
				}
			}
		}
	}()

	return out, unsub, nil
}

// ListenConn abstracts a dedicated non-pooled pgx connection for LISTEN/NOTIFY + WaitForNotification.
type ListenConn interface {
	Exec(ctx context.Context, sql string, arguments ...any) (pgconn.CommandTag, error)
	WaitForNotification(ctx context.Context) (*pgconn.Notification, error)
	Close(ctx context.Context) error
}

// PostgresBroker implements multi-replica StreamBroker using dedicated LISTEN/NOTIFY
// with automatic fallback to cursor polling when LISTEN is unavailable or drops (e.g. PgBouncer).
type PostgresBroker struct {
	store               RunIndex
	dsn                 string
	dialListen          func(ctx context.Context, dsn string) (ListenConn, error)
	notifyExec          func(ctx context.Context, workflowID string) error
	notifyMissionExec   func(ctx context.Context, missionID string) error
	pollInterval        time.Duration
}

// NewPostgresBroker constructs a PostgresBroker backed by store and a direct non-pooled Postgres dsn.
func NewPostgresBroker(store RunIndex, directDSN string) *PostgresBroker {
	b := &PostgresBroker{
		store:        store,
		dsn:          strings.TrimSpace(directDSN),
		pollInterval: time.Second,
		dialListen: func(ctx context.Context, dsn string) (ListenConn, error) {
			return pgx.Connect(ctx, dsn)
		},
	}
	if pgStore, ok := store.(*PostgresStore); ok && pgStore.pool != nil {
		b.notifyExec = func(ctx context.Context, workflowID string) error {
			_, err := pgStore.pool.Exec(ctx, "SELECT pg_notify($1, $2)", pgNotifyChannel, workflowID)
			return err
		}
		b.notifyMissionExec = func(ctx context.Context, missionID string) error {
			_, err := pgStore.pool.Exec(ctx, "SELECT pg_notify($1, $2)", pgMissionNotifyChannel, missionID)
			return err
		}
	}
	return b
}

// PublishMission fans out msg to all active subscribers of missionID.
func (b *MemoryBroker) PublishMission(_ context.Context, missionID string, msg MissionMessageRecord) error {
	missionID = strings.TrimSpace(missionID)
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, ch := range b.missionSubs[missionID] {
		select {
		case ch <- cloneMissionMessage(msg):
		default:
		}
	}
	return nil
}

// SubscribeMission replays any persisted mission messages > afterSeq and streams live messages until cancelled.
func (b *MemoryBroker) SubscribeMission(ctx context.Context, missionID string, afterSeq int64) (<-chan MissionMessageRecord, func(), error) {
	missionID = strings.TrimSpace(missionID)
	out := make(chan MissionMessageRecord, 64)
	subCh := make(chan MissionMessageRecord, 64)

	b.mu.Lock()
	b.next++
	id := b.next
	if b.missionSubs == nil {
		b.missionSubs = make(map[string]map[uint64]chan MissionMessageRecord)
	}
	if b.missionSubs[missionID] == nil {
		b.missionSubs[missionID] = make(map[uint64]chan MissionMessageRecord)
	}
	b.missionSubs[missionID][id] = subCh
	b.mu.Unlock()

	cancelCtx, cancel := context.WithCancel(ctx)
	var once sync.Once
	unsub := func() {
		once.Do(func() {
			cancel()
			b.mu.Lock()
			if m := b.missionSubs[missionID]; m != nil {
				delete(m, id)
				if len(m) == 0 {
					delete(b.missionSubs, missionID)
				}
			}
			b.mu.Unlock()
		})
	}

	go func() {
		defer close(out)
		cursor := afterSeq
		if ms, ok := b.store.(MissionIndex); ok {
			if backlog, err := ms.ListMissionMessages(cancelCtx, auth.ReadScope{GlobalRead: true}, missionID, cursor, 500); err == nil {
				for _, msg := range backlog {
					if msg.Seq <= cursor {
						continue
					}
					select {
					case out <- cloneMissionMessage(msg):
						cursor = msg.Seq
					case <-cancelCtx.Done():
						return
					}
				}
			}
		}
		for {
			select {
			case <-cancelCtx.Done():
				return
			case msg := <-subCh:
				if msg.Seq > 0 && msg.Seq <= cursor {
					continue
				}
				if msg.Seq > cursor {
					cursor = msg.Seq
				}
				select {
				case out <- cloneMissionMessage(msg):
				case <-cancelCtx.Done():
					return
				}
			}
		}
	}()

	return out, unsub, nil
}

// Publish emits NOTIFY converge_run_events for workflowID across replicas.
func (b *PostgresBroker) Publish(ctx context.Context, workflowID string, _ RunEvent) error {
	workflowID = strings.TrimSpace(workflowID)
	if b.notifyExec != nil {
		return b.notifyExec(ctx, workflowID)
	}
	if b.dsn == "" || b.dialListen == nil {
		return nil
	}
	conn, err := b.dialListen(ctx, b.dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, "SELECT pg_notify($1, $2)", pgNotifyChannel, workflowID)
	return err
}

// Subscribe streams events > afterSeq, waking on LISTEN/NOTIFY and automatically falling back
// to 1s cursor polling when LISTEN is unsupported or drops.
func (b *PostgresBroker) Subscribe(ctx context.Context, workflowID string, afterSeq int64) (<-chan RunEvent, func(), error) {
	workflowID = strings.TrimSpace(workflowID)
	pollInterval := b.pollInterval
	if pollInterval <= 0 {
		pollInterval = time.Second
	}
	out := make(chan RunEvent, 64)
	cancelCtx, cancel := context.WithCancel(ctx)
	var once sync.Once
	unsub := func() { once.Do(cancel) }

	go func() {
		defer close(out)
		cursor := afterSeq

		drain := func() bool {
			if b.store == nil {
				return true
			}
			for {
				events, err := b.store.ListRunEvents(cancelCtx, auth.ReadScope{GlobalRead: true}, workflowID, cursor, 200)
				if err != nil {
					return false
				}
				for _, ev := range events {
					if ev.Seq <= cursor {
						continue
					}
					select {
					case out <- cloneRunEvent(ev):
						cursor = ev.Seq
					case <-cancelCtx.Done():
						return false
					}
				}
				if len(events) < 200 {
					return true
				}
			}
		}

		// Initial replay.
		_ = drain()

		// Try dedicated LISTEN connection; if it fails or drops, degrade smoothly to polling.
		if b.dsn != "" && b.dialListen != nil {
			if conn, err := b.dialListen(cancelCtx, b.dsn); err == nil {
				if _, lerr := conn.Exec(cancelCtx, "LISTEN "+pgNotifyChannel); lerr == nil {
					notifyCh := make(chan string, 16)
					errCh := make(chan struct{}, 1)
					go func() {
						defer func() { _ = conn.Close(context.Background()) }()
						for {
							n, werr := conn.WaitForNotification(cancelCtx)
							if werr != nil {
								errCh <- struct{}{}
								return
							}
							if n == nil || n.Payload == "" || n.Payload == workflowID {
								select {
								case notifyCh <- workflowID:
								default:
								}
							}
						}
					}()

					ticker := time.NewTicker(pollInterval)
					defer ticker.Stop()
					listenFailed := false
					for !listenFailed {
						select {
						case <-cancelCtx.Done():
							return
						case <-notifyCh:
							_ = drain()
						case <-ticker.C:
							_ = drain()
						case <-errCh:
							listenFailed = true
						}
					}
				} else {
					_ = conn.Close(cancelCtx)
				}
			}
		}

		// Cursor polling fallback mode (1s default, e.g. under PgBouncer transaction pooling).
		ticker := time.NewTicker(pollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-cancelCtx.Done():
				return
			case <-ticker.C:
				_ = drain()
			}
		}
	}()

	return out, unsub, nil
}

func cloneRunEvent(ev RunEvent) RunEvent {
	ev.PayloadJSON = slices.Clone(ev.PayloadJSON)
	return ev
}

func cloneMissionMessage(msg MissionMessageRecord) MissionMessageRecord {
	msg.StructuredCardJSON = slices.Clone(msg.StructuredCardJSON)
	return msg
}

// PublishMission emits NOTIFY converge_mission_events for missionID across replicas.
func (b *PostgresBroker) PublishMission(ctx context.Context, missionID string, _ MissionMessageRecord) error {
	missionID = strings.TrimSpace(missionID)
	if b.notifyMissionExec != nil {
		return b.notifyMissionExec(ctx, missionID)
	}
	if b.dsn == "" || b.dialListen == nil {
		return nil
	}
	conn, err := b.dialListen(ctx, b.dsn)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(ctx) }()
	_, err = conn.Exec(ctx, "SELECT pg_notify($1, $2)", pgMissionNotifyChannel, missionID)
	return err
}

// SubscribeMission streams messages > afterSeq, waking on LISTEN/NOTIFY converge_mission_events
// and automatically falling back to 1s cursor polling when LISTEN is unavailable or drops.
func (b *PostgresBroker) SubscribeMission(ctx context.Context, missionID string, afterSeq int64) (<-chan MissionMessageRecord, func(), error) {
	missionID = strings.TrimSpace(missionID)
	pollInterval := b.pollInterval
	if pollInterval <= 0 {
		pollInterval = time.Second
	}
	out := make(chan MissionMessageRecord, 64)
	cancelCtx, cancel := context.WithCancel(ctx)
	var once sync.Once
	unsub := func() { once.Do(cancel) }

	go func() {
		defer close(out)
		cursor := afterSeq
		ms, _ := b.store.(MissionIndex)

		drain := func() bool {
			if ms == nil {
				return true
			}
			for {
				msgs, err := ms.ListMissionMessages(cancelCtx, auth.ReadScope{GlobalRead: true}, missionID, cursor, 200)
				if err != nil {
					return false
				}
				for _, m := range msgs {
					if m.Seq <= cursor {
						continue
					}
					select {
					case out <- cloneMissionMessage(m):
						cursor = m.Seq
					case <-cancelCtx.Done():
						return false
					}
				}
				if len(msgs) < 200 {
					return true
				}
			}
		}

		_ = drain()

		if b.dsn != "" && b.dialListen != nil {
			if conn, err := b.dialListen(cancelCtx, b.dsn); err == nil {
				if _, lerr := conn.Exec(cancelCtx, "LISTEN "+pgMissionNotifyChannel); lerr == nil {
					notifyCh := make(chan string, 16)
					errCh := make(chan struct{}, 1)
					go func() {
						defer func() { _ = conn.Close(context.Background()) }()
						for {
							n, werr := conn.WaitForNotification(cancelCtx)
							if werr != nil {
								errCh <- struct{}{}
								return
							}
							if n == nil || n.Payload == "" || n.Payload == missionID {
								select {
								case notifyCh <- missionID:
								default:
								}
							}
						}
					}()

					ticker := time.NewTicker(pollInterval)
					defer ticker.Stop()
					listenFailed := false
					for !listenFailed {
						select {
						case <-cancelCtx.Done():
							return
						case <-notifyCh:
							_ = drain()
						case <-ticker.C:
							_ = drain()
						case <-errCh:
							listenFailed = true
						}
					}
				} else {
					_ = conn.Close(cancelCtx)
				}
			}
		}

		ticker := time.NewTicker(pollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-cancelCtx.Done():
				return
			case <-ticker.C:
				_ = drain()
			}
		}
	}()

	return out, unsub, nil
}
