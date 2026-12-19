package harness

import (
	"context"
	"fmt"
	"sync"
	"time"
)

func caseF11(ctx context.Context, b *Backend) Result {
	if err := seedLawyers(ctx, b); err != nil {
		return Bad("1 insert, 49 slot conflicts, 1 active row", nil, "seed: "+err.Error())
	}
	const racers = 50
	const replayRacers = 10
	slot := SlotStart(time.Date(2027, 6, 7, 0, 0, 0, 0, time.UTC), 10, 0).UnixMilli()

	var mu sync.Mutex
	inserted, conflicts, errs := 0, 0, 0
	errSamples := map[string]int{}
	ids := map[string]bool{}

	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < racers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			id, ins, err := book(ctx, b, Appointment{
				ID: RandKey("race"), LawyerID: "L1", UserID: fmt.Sprintf("u-%d", i),
				StartMS: slot, IdemKey: fmt.Sprintf("race-%d", i), PayloadHash: "p",
			})
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err != nil:
				errs++
				errSamples[shortErr(err)]++
			case ins:
				inserted++
				ids[id] = true
			default:
				conflicts++
			}
		}(i)
	}
	close(start)
	wg.Wait()

	active, aerr := activeCount(ctx, b, "L1", slot)
	if aerr != nil {
		return Bad("exactly one winner for one slot", nil, "active count: "+aerr.Error())
	}

	// Phase 2: same user, same key, same payload, 10 concurrent replays.
	user := "u-replay-" + RandHex(3)
	key := "replay-" + RandHex(3)
	replayRows := 0
	var wg2 sync.WaitGroup
	start2 := make(chan struct{})
	var replayMu sync.Mutex
	for i := 0; i < replayRacers; i++ {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			<-start2
			_, ins, err := book(ctx, b, Appointment{
				ID: RandKey("rep"), LawyerID: "L2", UserID: user,
				StartMS: slot + 1800000, IdemKey: key, PayloadHash: "same",
			})
			if err == nil && ins {
				replayMu.Lock()
				replayRows++
				replayMu.Unlock()
			}
		}()
	}
	close(start2)
	wg2.Wait()
	total, _ := b.Count(ctx, "appointments", "user_id = ? AND idem_key = ?", user, key)

	actual := map[string]any{
		"racers": racers, "inserted": inserted, "conflicts": conflicts, "errors": errs,
		"error_samples": errSamples, "active_rows": active, "distinct_ids": len(ids),
		"replay_racers": replayRacers, "replay_inserted": replayRows, "replay_total_rows": total,
	}
	if inserted != 1 || conflicts != racers-1 || errs != 0 || active != 1 {
		return Bad("1 insert, 49 slot conflicts, 1 active row", actual, "race invariant broken")
	}
	if total > 1 {
		return Bad("concurrent identical retries leave one row", actual, "duplicate idempotent rows")
	}
	return OK("1 insert, 49 slot conflicts, 1 active row", actual)
}
