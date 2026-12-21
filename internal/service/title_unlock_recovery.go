package service

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/store"
)

// TitleUnlockRecoverySummary is local, durable state: reading it does not need
// the profile permission whose removal may have prevented expiry cleanup.
type TitleUnlockRecoverySummary struct {
	ActiveCount  int                       `json:"active_count"`
	PendingCount int                       `json:"pending_count"`
	Items        []TitleUnlockRecoveryItem `json:"items"`
}

type TitleUnlockRecoveryItem struct {
	PassID         string    `json:"pass_id"`
	BinID          string    `json:"bin_id"`
	Username       string    `json:"username"`
	ProfileName    string    `json:"profile_name"`
	TitleName      string    `json:"title_name"`
	ExpiresAt      time.Time `json:"expires_at"`
	PendingCleanup bool      `json:"pending_cleanup"`
}

func titleUnlockRecovery(st *store.Store, now time.Time) TitleUnlockRecoverySummary {
	out := TitleUnlockRecoverySummary{Items: []TitleUnlockRecoveryItem{}}
	if st == nil {
		return out
	}
	for _, pass := range st.ListAllTimedPasses() {
		if pass.Kind != "title_unlock" || pass.PreExistingAllowed {
			continue
		}
		pending := strings.TrimSpace(pass.RevertError) != "" ||
			(store.IsLiveTimedPassStatus(pass.Status) && !now.Before(pass.ExpiresAt))
		if !pending && !store.IsLiveTimedPassStatus(pass.Status) {
			continue
		}
		if pending {
			out.PendingCount++
		} else {
			out.ActiveCount++
		}
		out.Items = append(out.Items, TitleUnlockRecoveryItem{
			PassID: pass.ID, BinID: pass.BinID, Username: pass.Username,
			ProfileName: pass.ProfileName, TitleName: pass.TitleName,
			ExpiresAt: pass.ExpiresAt, PendingCleanup: pending,
		})
	}
	sort.Slice(out.Items, func(i, j int) bool {
		if out.Items[i].PendingCleanup != out.Items[j].PendingCleanup {
			return out.Items[i].PendingCleanup
		}
		if !out.Items[i].ExpiresAt.Equal(out.Items[j].ExpiresAt) {
			return out.Items[i].ExpiresAt.Before(out.Items[j].ExpiresAt)
		}
		return out.Items[i].PassID < out.Items[j].PassID
	})
	return out
}

func (s *Service) GetOwnerTitleUnlockRecovery(_ context.Context, viewer Viewer) (TitleUnlockRecoverySummary, error) {
	if !viewer.Admin {
		return TitleUnlockRecoverySummary{}, errForbidden("Only server administrators can view title unlock recovery.")
	}
	s.mu.RLock()
	st := s.store
	s.mu.RUnlock()
	if st == nil {
		return TitleUnlockRecoverySummary{}, errBadRequest("Bins store is not initialized.")
	}
	return titleUnlockRecovery(st, s.now().UTC()), nil
}

// RetryOwnerTitleUnlockRecovery works even when a Bin has been removed. It
// retains the original rollback scope checks and uses only current upstream
// authority; a revoked profile permission must be restored before it can work.
func (s *Service) RetryOwnerTitleUnlockRecovery(ctx context.Context, passID string, viewer Viewer) (TimedPassView, error) {
	if !viewer.Admin {
		return TimedPassView{}, errForbidden("Only server administrators can retry title unlock recovery.")
	}
	st, cl, err := s.deps()
	if err != nil {
		return TimedPassView{}, err
	}
	pass, err := st.GetTimedPass(passID)
	if errors.Is(err, store.ErrTimedPassNotFound) || (err == nil && pass.Kind != "title_unlock") {
		return TimedPassView{}, errNotFound("Title unlock pass not found.")
	}
	if err != nil {
		return TimedPassView{}, err
	}
	unlock := s.lockBin(pass.BinID)
	defer unlock()
	pass, err = st.GetTimedPass(passID)
	if err != nil {
		return TimedPassView{}, err
	}
	now := s.now().UTC()
	if strings.TrimSpace(pass.RevertError) == "" {
		if !store.IsLiveTimedPassStatus(pass.Status) {
			return toTimedPassView(pass, now), nil
		}
		if now.Before(pass.ExpiresAt) {
			return TimedPassView{}, errConflict("This pass is still active and has no failed rollback to retry.")
		}
	}
	target := store.TimedPassStatusRevoked
	if !now.Before(pass.ExpiresAt) {
		target = store.TimedPassStatusExpired
	}
	defer s.invalidateReadCache()
	reverted, err := s.revertTimedPass(ctx, st, cl, pass, target, viewer.UserID, viewer.UserName, nil)
	if err != nil {
		return TimedPassView{}, err
	}
	return toTimedPassView(reverted, now), nil
}
