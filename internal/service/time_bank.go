package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bakes82/silo-bins/internal/siloclient"
	"github.com/bakes82/silo-bins/internal/store"
)

const maxTimeBankTxsPerMember = 60

type MemberScreenTimeBankView struct {
	UserID           int                      `json:"user_id"`
	Username         string                   `json:"username"`
	SubGroupName     string                   `json:"sub_group_name,omitempty"`
	BalanceMinutes   int                      `json:"balance_minutes"`
	ProfileBalances  map[string]int           `json:"profile_balances,omitempty"`
	LastRolloverDate string                   `json:"last_rollover_date,omitempty"`
	Transactions     []store.ScreenTimeBankTx `json:"transactions"`
	EligibleRuleIDs  []string                 `json:"eligible_rule_ids,omitempty"`
}

type BinTimeBankView struct {
	Config  store.ScreenTimeBankConfig `json:"config"`
	Members []MemberScreenTimeBankView `json:"members"`
}

type TimeBankAdjustInput struct {
	UserID    int    `json:"user_id"`
	ProfileID string `json:"profile_id,omitempty"`
	Minutes   int    `json:"minutes"`
	Note      string `json:"note,omitempty"`
}

type TimeBankRedeemInput struct {
	Minutes int    `json:"minutes"`
	RuleID  string `json:"rule_id,omitempty"`
}

type MemberHubTimeBankRuleRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type MemberHubTimeBankView struct {
	Enabled               bool                       `json:"enabled"`
	RolloverEnabled       bool                       `json:"rollover_enabled"`
	MaxRolloverPerDayMins int                        `json:"max_rollover_per_day_minutes"`
	MaxBankBalanceMins    int                        `json:"max_bank_balance_minutes"`
	RedeemStepMins        int                        `json:"redeem_step_minutes"`
	BalanceMinutes        int                        `json:"balance_minutes"`
	RewardNotePresets     []string                   `json:"reward_note_presets,omitempty"`
	Transactions          []store.ScreenTimeBankTx   `json:"transactions"`
	EligibleRules         []MemberHubTimeBankRuleRef `json:"eligible_rules"`
	LastGrantedMinutes    int                        `json:"last_granted_minutes,omitempty"`
	LastChargedMinutes    int                        `json:"last_charged_minutes,omitempty"`
	Caveat                string                     `json:"caveat,omitempty"`
}

// bankProfileScopeKey returns ("profile:<profileID>", true) for non-primary
// secondary/child profiles so siblings sharing one account maintain strictly
// isolated reward balances. Primary / single-profile accounts use account balance.
func bankProfileScopeKey(profileID string, isPrimaryProfile bool) (string, bool) {
	pid := strings.TrimSpace(profileID)
	if !isPrimaryProfile && pid != "" {
		return "profile:" + pid, true
	}
	return "", false
}

// getProfileScopedBankBalance reads strictly from ProfileBalances["profile:<id>"]
// for non-primary secondary/child profiles so sibling reward credits NEVER
// silently inherit or pool the primary account's or another sibling's balance.
func getProfileScopedBankBalance(bank store.MemberScreenTimeBank, profileID string, isPrimaryProfile bool) int {
	if key, scoped := bankProfileScopeKey(profileID, isPrimaryProfile); scoped {
		if bank.ProfileBalances == nil {
			return 0
		}
		return bank.ProfileBalances[key]
	}
	return bank.BalanceMinutes
}

// getEffectiveMemberBankBalance returns the profile's own isolated balance when
// profile-scoped balances are in use on this account, falling back to legacy
// account-level BalanceMinutes only when no profile-scoped balances exist yet.
func getEffectiveMemberBankBalance(bank store.MemberScreenTimeBank, profileID string, isPrimaryProfile bool) int {
	if key, scoped := bankProfileScopeKey(profileID, isPrimaryProfile); scoped {
		if len(bank.ProfileBalances) > 0 {
			return bank.ProfileBalances[key]
		}
		return bank.BalanceMinutes
	}
	return bank.BalanceMinutes
}

func setMemberBankBalance(bank *store.MemberScreenTimeBank, profileID string, isPrimaryProfile bool, balance int) {
	if key, scoped := bankProfileScopeKey(profileID, isPrimaryProfile); scoped {
		if bank.ProfileBalances == nil {
			bank.ProfileBalances = make(map[string]int)
		}
		bank.ProfileBalances[key] = balance
		return
	}
	bank.BalanceMinutes = balance
}

func debitMemberBankBalance(bank *store.MemberScreenTimeBank, profileID string, isPrimaryProfile bool, nextBalance int) {
	if key, scoped := bankProfileScopeKey(profileID, isPrimaryProfile); scoped {
		if len(bank.ProfileBalances) > 0 {
			bank.ProfileBalances[key] = nextBalance
			return
		}
		bank.BalanceMinutes = nextBalance
		return
	}
	bank.BalanceMinutes = nextBalance
}

func filterBankTransactionsForProfile(bank store.MemberScreenTimeBank, profileID string, isPrimaryProfile bool) []store.ScreenTimeBankTx {
	pid := strings.TrimSpace(profileID)
	txs := bank.Transactions
	out := make([]store.ScreenTimeBankTx, 0, len(txs))
	if !isPrimaryProfile && pid != "" {
		if len(bank.ProfileBalances) > 0 {
			for _, tx := range txs {
				if strings.TrimSpace(tx.ProfileID) == pid {
					out = append(out, tx)
				}
			}
			return out
		}
		for _, tx := range txs {
			txPID := strings.TrimSpace(tx.ProfileID)
			if txPID == "" || txPID == pid {
				out = append(out, tx)
			}
		}
		return out
	}
	for _, tx := range txs {
		txPID := strings.TrimSpace(tx.ProfileID)
		if txPID == "" || (pid != "" && txPID == pid) {
			out = append(out, tx)
		}
	}
	return out
}

func ruleHasDailyCap(r store.TimeRule) bool {
	return r.DailyLimitMinutes > 0 || r.WeekendLimitMinutes > 0
}

func ruleHasAnyQuotaCap(r store.TimeRule) bool {
	return r.DailyLimitMinutes > 0 || r.WeekendLimitMinutes > 0 || r.WeeklyLimitMinutes > 0
}

// eligibleTimeBankRulesForMember returns enabled Time Control rules covering the
// member that can accept bonus time (daily-capped rules ordered before weekly-only rules).
func eligibleTimeBankRulesForMember(rules []store.TimeRule, userID int, groupID int64, profileID string) []store.TimeRule {
	daily := make([]store.TimeRule, 0)
	weekly := make([]store.TimeRule, 0)
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		if !ruleMatchesMemberViewer(r, userID, groupID, profileID) {
			continue
		}
		if ruleHasDailyCap(r) {
			daily = append(daily, r)
		} else if r.WeeklyLimitMinutes > 0 {
			weekly = append(weekly, r)
		}
	}
	return append(daily, weekly...)
}

func buildBinTimeBankView(st *store.Store, scope *binScope) BinTimeBankView {
	rules := st.ListTimeRules(scope.bin.ID)
	sortedMembers := make([]siloclient.AdminUser, len(scope.members))
	copy(sortedMembers, scope.members)
	sort.Slice(sortedMembers, func(i, j int) bool {
		return strings.ToLower(sortedMembers[i].Username) < strings.ToLower(sortedMembers[j].Username)
	})

	views := make([]MemberScreenTimeBankView, 0, len(sortedMembers))
	for _, m := range sortedMembers {
		uid := m.NumericID()
		gid := m.NumericGroupID()
		subGroupName := ""
		if grp, ok := scope.groupByID[gid]; ok {
			subGroupName = grp.Name
		}

		bank := scope.bin.TimeBanks[uid]
		txs := slices.Clone(bank.Transactions)
		if txs == nil {
			txs = []store.ScreenTimeBankTx{}
		}

		eligible := eligibleTimeBankRulesForMember(rules, uid, gid, "")
		eligibleIDs := make([]string, 0, len(eligible))
		for _, r := range eligible {
			eligibleIDs = append(eligibleIDs, r.ID)
		}

		var profBalances map[string]int
		if len(bank.ProfileBalances) > 0 {
			profBalances = make(map[string]int, len(bank.ProfileBalances))
			for k, v := range bank.ProfileBalances {
				profBalances[k] = v
			}
		}

		views = append(views, MemberScreenTimeBankView{
			UserID:           uid,
			Username:         m.Username,
			SubGroupName:     subGroupName,
			BalanceMinutes:   bank.BalanceMinutes,
			ProfileBalances:  profBalances,
			LastRolloverDate: bank.LastRolloverDate,
			Transactions:     txs,
			EligibleRuleIDs:  eligibleIDs,
		})
	}

	cfg := scope.bin.TimeBankConfig
	cfg.RewardNotePresets = slices.Clone(store.NormalizeRewardNotePresets(cfg.RewardNotePresets))

	return BinTimeBankView{
		Config:  cfg,
		Members: views,
	}
}

func (s *Service) GetBinTimeBank(ctx context.Context, binID string, viewer Viewer) (BinTimeBankView, error) {
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, false)
	if err != nil {
		return BinTimeBankView{}, err
	}
	return buildBinTimeBankView(st, scope), nil
}

func (s *Service) UpdateBinTimeBankConfig(ctx context.Context, binID string, viewer Viewer, in store.ScreenTimeBankConfig) (BinTimeBankView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, _, scope, err := s.authorizeManager(ctx, binID, viewer, true)
	if err != nil {
		return BinTimeBankView{}, err
	}

	if in.MaxRolloverPerDayMins < 0 || in.MaxRolloverPerDayMins > 240 {
		return BinTimeBankView{}, errBadRequest("Max daily rollover must be between 0 and 240 minutes.")
	}
	if in.MaxBankBalanceMins < 15 || in.MaxBankBalanceMins > 1440 {
		return BinTimeBankView{}, errBadRequest("Max bank balance must be between 15 and 1440 minutes.")
	}
	if in.RedeemStepMins < 5 || in.RedeemStepMins > 120 {
		return BinTimeBankView{}, errBadRequest("Redeem step must be between 5 and 120 minutes.")
	}
	in.RewardNotePresets = store.NormalizeRewardNotePresets(in.RewardNotePresets)

	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		p.TimeBankConfig = in
		return nil
	})
	if errors.Is(err, store.ErrBinNotFound) {
		return BinTimeBankView{}, errNotFound("Bin not found.")
	}
	if err != nil {
		return BinTimeBankView{}, err
	}
	scope.bin = updated

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     s.now().UTC(),
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "time_bank.config",
		Target:        updated.Name,
		Detail: fmt.Sprintf(
			"Enabled=%v, rollover=%v (max %dm/day), max balance=%dm, redeem step=%dm",
			updated.TimeBankConfig.Enabled,
			updated.TimeBankConfig.RolloverEnabled,
			updated.TimeBankConfig.MaxRolloverPerDayMins,
			updated.TimeBankConfig.MaxBankBalanceMins,
			updated.TimeBankConfig.RedeemStepMins,
		),
	})

	return buildBinTimeBankView(st, scope), nil
}

func (s *Service) AdjustBinTimeBank(ctx context.Context, binID string, viewer Viewer, in TimeBankAdjustInput) (BinTimeBankView, error) {
	unlock := s.lockBin(binID)
	defer unlock()
	st, cl, scope, err := s.authorizeHelper(ctx, binID, viewer, true)
	if err != nil {
		return BinTimeBankView{}, err
	}

	if in.UserID <= 0 {
		return BinTimeBankView{}, errBadRequest("A Bin member must be selected.")
	}
	member, err := scope.assertMemberInBin(in.UserID)
	if err != nil {
		return BinTimeBankView{}, err
	}
	if in.Minutes == 0 || in.Minutes < -360 || in.Minutes > 360 {
		return BinTimeBankView{}, errBadRequest("Adjustment minutes must be non-zero and between -360 and +360.")
	}
	note := strings.TrimSpace(in.Note)
	if runes := []rune(note); len(runes) > 200 {
		note = strings.TrimSpace(string(runes[:200]))
	}

	targetProfileID := strings.TrimSpace(in.ProfileID)
	targetProfileName := ""
	terms := s.currentTerms()
	targetIsPrimary := true
	if targetProfileID != "" {
		profs, pErr := cl.ListUserProfiles(ctx, member.NumericID())
		if pErr != nil {
			return BinTimeBankView{}, errBadRequest("Unable to verify selected profile for this member.")
		}
		var matched *siloclient.UserProfile
		for i := range profs {
			if profs[i].ID == targetProfileID {
				cp := profs[i]
				matched = &cp
				break
			}
		}
		if matched == nil {
			return BinTimeBankView{}, errBadRequest(fmt.Sprintf("Selected profile does not belong to that %s member.", terms.GroupSingular))
		}
		targetProfileName = strings.TrimSpace(matched.Name)
		targetIsPrimary = matched.IsPrimary
		if !canQuickActOnTarget(viewer, scope.bin, member.NumericID(), matched) {
			return BinTimeBankView{}, errForbidden(fmt.Sprintf("You cannot adjust %s for a protected %s.", terms.TimeBank, terms.ManagerRole))
		}
	}

	now := s.now().UTC()
	var applied int
	var nextBal int
	var tx store.ScreenTimeBankTx

	updated, err := st.UpdateBin(binID, func(p *store.Bin) error {
		if p.TimeBanks == nil {
			p.TimeBanks = make(map[int]store.MemberScreenTimeBank)
		}
		bank := p.TimeBanks[in.UserID]
		bank.UserID = in.UserID
		bank.Username = member.Username

		maxBal := p.TimeBankConfig.MaxBankBalanceMins
		if maxBal <= 0 {
			maxBal = 180
		}
		prevBal := getProfileScopedBankBalance(bank, targetProfileID, targetIsPrimary)
		nextBal = prevBal + in.Minutes
		if nextBal < 0 {
			nextBal = 0
		}
		if nextBal > maxBal {
			nextBal = maxBal
		}
		applied = nextBal - prevBal

		kind := store.TimeBankTxDeposit
		if in.Minutes < 0 {
			kind = store.TimeBankTxDeduct
		}

		setMemberBankBalance(&bank, targetProfileID, targetIsPrimary, nextBal)
		tx = store.ScreenTimeBankTx{
			ID:            store.NewTimeBankTxID(),
			Timestamp:     now,
			Kind:          kind,
			Minutes:       applied,
			BalanceAfter:  nextBal,
			ProfileID:     targetProfileID,
			ProfileName:   targetProfileName,
			Note:          note,
			ActorUserID:   viewer.UserID,
			ActorUsername: viewer.UserName,
		}
		bank.Transactions = append([]store.ScreenTimeBankTx{tx}, bank.Transactions...)
		if len(bank.Transactions) > maxTimeBankTxsPerMember {
			bank.Transactions = bank.Transactions[:maxTimeBankTxsPerMember]
		}
		p.TimeBanks[in.UserID] = bank
		return nil
	})
	if errors.Is(err, store.ErrBinNotFound) {
		return BinTimeBankView{}, errNotFound("Bin not found.")
	}
	if err != nil {
		return BinTimeBankView{}, err
	}
	scope.bin = updated

	var detail string
	if in.Minutes > 0 {
		detail = fmt.Sprintf("Deposited +%dm to %s's %s (balance: %dm)", applied, member.Username, terms.TimeBank, nextBal)
	} else {
		detail = fmt.Sprintf("Deducted %dm from %s's %s (balance: %dm)", -applied, member.Username, terms.TimeBank, nextBal)
	}
	if note != "" {
		detail += " — " + note
	}

	_ = s.recordAudit(st, store.AuditEntry{
		Timestamp:     now,
		BinID:         binID,
		ActorUserID:   viewer.UserID,
		ActorUsername: viewer.UserName,
		Action:        "time_bank.adjust",
		Target:        member.Username,
		Detail:        detail,
	})

	title := fmt.Sprintf("%s Deposit: %s", terms.TimeBank, member.Username)
	color := 0x10b981
	if in.Minutes < 0 {
		title = fmt.Sprintf("%s Deduction: %s", terms.TimeBank, member.Username)
		color = 0xf59e0b
	}
	fields := []webhookField{
		{Name: "Member", Value: member.Username, Inline: true},
		{Name: "Change", Value: fmt.Sprintf("%+dm", applied), Inline: true},
		{Name: "New Balance", Value: fmt.Sprintf("%dm", nextBal), Inline: true},
		{Name: "Updated By", Value: viewer.UserName, Inline: true},
	}
	if note != "" {
		fields = append(fields, webhookField{Name: "Note", Value: note, Inline: false})
	}
	s.dispatchBinWebhookEvent(ctx, binID, WebhookEventTimeBank, tx.ID, 0, webhookMessage{
		Title:       title,
		Description: detail,
		Color:       color,
		Fields:      fields,
		Timestamp:   now,
	})

	return buildBinTimeBankView(st, scope), nil
}

func (s *Service) RedeemMyBinTimeBank(ctx context.Context, viewer Viewer, in TimeBankRedeemInput) (MemberHubView, error) {
	st, cl, err := s.deps()
	if err != nil {
		return MemberHubView{}, err
	}
	if in.Minutes <= 0 {
		return MemberHubView{}, errBadRequest("Minutes to redeem must be greater than zero.")
	}
	if in.Minutes > 1440 {
		return MemberHubView{}, errBadRequest("Cannot redeem more than 1440 minutes at once.")
	}

	groups, err := cl.ListAccessGroups(ctx)
	if err != nil {
		return MemberHubView{}, err
	}
	users, err := cl.ListUsers(ctx)
	if err != nil {
		return MemberHubView{}, err
	}

	var me siloclient.AdminUser
	foundMe := false
	for _, u := range users {
		if u.NumericID() == viewer.UserID {
			me = u
			foundMe = true
			break
		}
	}
	if !foundMe {
		me, _, err = cl.GetUser(ctx, viewer.UserID)
		if err != nil {
			return MemberHubView{}, err
		}
	}

	// Derive the member's access group & Bin authoritatively from Silo (never trust client headers).
	gid := me.NumericGroupID()
	var parentID int64
	if gid > 0 {
		for _, g := range groups {
			if g.NumericID() == gid {
				parentID = g.NumericParentID()
				break
			}
		}
	}
	bin, ok := st.FindBinByGroup(gid, parentID)
	if !ok {
		return MemberHubView{}, errNotFound("Your account is not assigned to a Bin.")
	}

	// Resolve acting profile authoritatively using the exact same helper as GetMemberHub (F16).
	actingProf, isPrimaryProfile, _ := resolveMemberHubActingProfile(ctx, cl, viewer)
	actingProfileID := strings.TrimSpace(actingProf.ID)
	actingProfileName := strings.TrimSpace(actingProf.Name)

	actorName := strings.TrimSpace(me.Username)
	if actorName == "" {
		actorName = strings.TrimSpace(viewer.UserName)
	}

	unlock := s.lockBin(bin.ID)
	var redeemErr error
	var appliedDelta int
	func() {
		defer unlock()

		freshBin, pErr := st.GetBin(bin.ID)
		if pErr != nil {
			if errors.Is(pErr, store.ErrBinNotFound) {
				redeemErr = errNotFound("Bin not found.")
			} else {
				redeemErr = pErr
			}
			return
		}
		terms := s.currentTerms()
		if !freshBin.TimeBankConfig.Enabled {
			redeemErr = errForbidden(fmt.Sprintf("%s is not enabled for this %s.", terms.TimeBank, terms.GroupSingular))
			return
		}

		bank := freshBin.TimeBanks[viewer.UserID]
		availBal := getEffectiveMemberBankBalance(bank, actingProfileID, isPrimaryProfile)
		if availBal < in.Minutes {
			redeemErr = errBadRequest(fmt.Sprintf("Insufficient %s balance (%dm available, requested %dm).", terms.TimeBank, availBal, in.Minutes))
			return
		}

		rules := st.ListTimeRules(freshBin.ID)
		reqRuleID := strings.TrimSpace(in.RuleID)
		now := s.now()
		var nextBal int
		var tx store.ScreenTimeBankTx
		var updatedBin store.Bin
		var targetLabel string

		if reqRuleID == "" {
			// HH-14: Simplified My Bin redemption without rule_id — automatically
			// resolves eligible budget rules for the acting profile and applies a
			// strictly profile-scoped PersonBonus (Wave 1) so sibling profiles on
			// a shared account are NEVER affected!
			eligible := eligibleTimeBankRulesForMember(rules, viewer.UserID, gid, actingProfileID)
			if len(eligible) == 0 {
				redeemErr = errBadRequest("No active watch-time allowance applies to your profile.")
				return
			}
			// Pick highest-specificity rule for timezone / reporting.
			bestRule := eligible[0]
			bestRank := memberAskRuleSpecificity(bestRule.ScopeKind)
			for _, cand := range eligible[1:] {
				if r := memberAskRuleSpecificity(cand.ScopeKind); r < bestRank {
					bestRule = cand
					bestRank = r
				}
			}
			loc := loadRuleLocation(bestRule.Timezone)
			todayStr := now.In(loc).Format("2006-01-02")
			targetKey := store.PersonTargetKey(viewer.UserID, actingProfileID)
			profLabel := strings.TrimSpace(actingProf.Name)
			if profLabel == "" {
				profLabel = actorName
			}
			targetLabel = profLabel

			var delta int
			uBin, uErr := st.UpdateBin(freshBin.ID, func(p *store.Bin) error {
				if !p.TimeBankConfig.Enabled {
					return errForbidden(fmt.Sprintf("%s is not enabled for this %s.", terms.TimeBank, terms.GroupSingular))
				}
				if p.TimeBanks == nil {
					p.TimeBanks = make(map[int]store.MemberScreenTimeBank)
				}
				cur := p.TimeBanks[viewer.UserID]
				curBal := getEffectiveMemberBankBalance(cur, actingProfileID, isPrimaryProfile)
				if curBal < in.Minutes {
					return errBadRequest(fmt.Sprintf("Insufficient %s balance (%dm available, requested %dm).", terms.TimeBank, curBal, in.Minutes))
				}

				store.PruneBinPersonOverrides(p, now)
				if p.PersonBonuses == nil {
					p.PersonBonuses = make(map[string]map[string]int)
				}
				if p.PersonBonuses[targetKey] == nil {
					p.PersonBonuses[targetKey] = make(map[string]int)
				}
				prevBonus := p.PersonBonuses[targetKey][todayStr]
				nextBonus := prevBonus + in.Minutes
				if nextBonus > 1440 {
					nextBonus = 1440
				}
				granted := nextBonus - prevBonus
				if granted <= 0 {
					return errBadRequest("Today's bonus time is already at the maximum daily cap (1,440 minutes).")
				}
				p.PersonBonuses[targetKey][todayStr] = nextBonus

				cur.UserID = viewer.UserID
				cur.Username = actorName
				nextBal = curBal - granted
				debitMemberBankBalance(&cur, actingProfileID, isPrimaryProfile, nextBal)
				tx = store.ScreenTimeBankTx{
					ID:             store.NewTimeBankTxID(),
					Timestamp:      now.UTC(),
					Kind:           store.TimeBankTxRedeem,
					Minutes:        -granted,
					BalanceAfter:   nextBal,
					ProfileID:      actingProfileID,
					ProfileName:    actingProfileName,
					Note:           fmt.Sprintf("Redeemed for %s", profLabel),
					ActorUserID:    viewer.UserID,
					ActorUsername:  actorName,
					TargetRuleID:   bestRule.ID,
					TargetRuleName: bestRule.Name,
				}
				cur.Transactions = append([]store.ScreenTimeBankTx{tx}, cur.Transactions...)
				if len(cur.Transactions) > maxTimeBankTxsPerMember {
					cur.Transactions = cur.Transactions[:maxTimeBankTxsPerMember]
				}
				p.TimeBanks[viewer.UserID] = cur
				delta = granted
				return nil
			})
			if uErr != nil {
				if errors.Is(uErr, store.ErrBinNotFound) {
					redeemErr = errNotFound("Bin not found.")
				} else {
					redeemErr = uErr
				}
				return
			}
			updatedBin = uBin
			appliedDelta = delta

			if sessions, _, sessErr := s.listSessionsByScope(ctx, cl); sessErr == nil {
				s.clearPersonSessionWarnings(viewer.UserID, actingProfileID, sessions)
				if s.hasScope(ctx, siloclient.ScopeAdminSessionsControl) {
					msgTerms := s.currentTerms()
					msg := fmt.Sprintf("Redeemed +%s from your %s!", formatDurationHM(appliedDelta), msgTerms.TimeBank)
					for _, sess := range sessions {
						if sess.SessionID == "" || sess.NumericUserID() != viewer.UserID {
							continue
						}
						if actingProfileID != "" && strings.TrimSpace(sess.ProfileID) != actingProfileID {
							continue
						}
						_ = cl.MessageSessionTitled(ctx, sess.SessionID, msgTerms.ManagerRole, msg, viewer.UserID)
					}
				}
			}

			detail := fmt.Sprintf("Redeemed +%dm for %s (remaining bank: %dm)", appliedDelta, targetLabel, nextBal)
			_ = s.recordAudit(st, store.AuditEntry{
				Timestamp:     now.UTC(),
				BinID:         freshBin.ID,
				ActorUserID:   viewer.UserID,
				ActorUsername: actorName,
				Action:        "time_bank.redeem",
				Target:        targetLabel,
				Detail:        detail,
			})
			s.dispatchBinWebhookEvent(ctx, freshBin.ID, WebhookEventTimeBank, tx.ID, 0, webhookMessage{
				Title:       fmt.Sprintf("%s Redeemed: %s", s.currentTerms().TimeBank, targetLabel),
				Description: fmt.Sprintf("%s redeemed +%dm from their %s (%dm remaining).", targetLabel, appliedDelta, s.currentTerms().TimeBank, nextBal),
				Color:       0x3b82f6,
				Fields: []webhookField{
					{Name: "Member", Value: targetLabel, Inline: true},
					{Name: "Redeemed", Value: fmt.Sprintf("+%dm", appliedDelta), Inline: true},
					{Name: "Remaining Bank", Value: fmt.Sprintf("%dm", nextBal), Inline: true},
				},
				Timestamp: now.UTC(),
			})
			return
		}

		// Legacy explicit rule_id targeting (preserves full backward compatibility).
		var targetRule store.TimeRule
		found := false
		for _, r := range rules {
			if r.ID == reqRuleID {
				targetRule = r
				found = true
				break
			}
		}
		if !found {
			redeemErr = errBadRequest("Selected Time Control rule does not belong to your Bin.")
			return
		}
		if !targetRule.Enabled {
			redeemErr = errBadRequest("Selected Time Control rule is currently disabled.")
			return
		}
		if !ruleMatchesMemberViewer(targetRule, viewer.UserID, gid, actingProfileID) {
			redeemErr = errForbidden("Selected Time Control rule does not apply to your account.")
			return
		}

		// F15: Atomically apply the clamped bonus AND debit ONLY the exact
		// granted appliedDelta in a single Store commit, with full rollback on
		// persistence failure and clean 400 rejection when already at the 1,440m cap.
		bankTerms := s.currentTerms()
		uBin, updatedRule, delta, txErr := st.RedeemTimeBankAtomic(
			freshBin.ID,
			targetRule.ID,
			func(r *store.TimeRule) (int, error) {
				d, err := mutateTimeRuleBonus(
					r,
					in.Minutes,
					false,
					fmt.Sprintf("Redeemed from %s", bankTerms.TimeBank),
					viewer.UserID,
					actorName,
					now,
				)
				if err != nil {
					return 0, err
				}
				if d <= 0 {
					return 0, errBadRequest("Today's bonus time is already at the maximum daily cap (1,440 minutes).")
				}
				return d, nil
			},
			func(p *store.Bin, rule store.TimeRule, granted int) error {
				if p.TimeBanks == nil {
					p.TimeBanks = make(map[int]store.MemberScreenTimeBank)
				}
				cur := p.TimeBanks[viewer.UserID]
				curBal := getEffectiveMemberBankBalance(cur, actingProfileID, isPrimaryProfile)
				if curBal < granted {
					return errBadRequest(fmt.Sprintf("Insufficient %s balance (%dm available, required %dm).", terms.TimeBank, curBal, granted))
				}
				cur.UserID = viewer.UserID
				cur.Username = actorName
				nextBal = curBal - granted
				debitMemberBankBalance(&cur, actingProfileID, isPrimaryProfile, nextBal)
				tx = store.ScreenTimeBankTx{
					ID:             store.NewTimeBankTxID(),
					Timestamp:      now.UTC(),
					Kind:           store.TimeBankTxRedeem,
					Minutes:        -granted,
					BalanceAfter:   nextBal,
					ProfileID:      actingProfileID,
					ProfileName:    actingProfileName,
					Note:           fmt.Sprintf("Redeemed onto %s", rule.Name),
					ActorUserID:    viewer.UserID,
					ActorUsername:  actorName,
					TargetRuleID:   rule.ID,
					TargetRuleName: rule.Name,
				}
				cur.Transactions = append([]store.ScreenTimeBankTx{tx}, cur.Transactions...)
				if len(cur.Transactions) > maxTimeBankTxsPerMember {
					cur.Transactions = cur.Transactions[:maxTimeBankTxsPerMember]
				}
				p.TimeBanks[viewer.UserID] = cur
				return nil
			},
		)
		if txErr != nil {
			if errors.Is(txErr, store.ErrTimeRuleNotFound) {
				redeemErr = errNotFound("Time rule not found.")
			} else if errors.Is(txErr, store.ErrBinNotFound) {
				redeemErr = errNotFound("Bin not found.")
			} else {
				redeemErr = txErr
			}
			return
		}
		updatedBin = uBin
		appliedDelta = delta
		s.clearRuleWarnings(updatedRule.ID)

		// Best-effort on-screen heads-up to member's active sessions matching the rule.
		if s.hasScope(ctx, siloclient.ScopeAdminSessionsControl) {
			if scope, sErr := buildBinScopeFromSnapshot(updatedBin, groups, users); sErr == nil {
				if sessions, _, sessErr := s.listSessionsByScope(ctx, cl); sessErr == nil {
					msgTerms := s.currentTerms()
					msg := fmt.Sprintf("Redeemed +%s from your %s!", formatDurationHM(appliedDelta), msgTerms.TimeBank)
					for _, sess := range sessions {
						if sess.SessionID == "" || sess.NumericUserID() != viewer.UserID {
							continue
						}
						if updatedRule.EnforcementMode == "transcode_only" && !sess.IsTranscoding() {
							continue
						}
						if ruleMatchesTarget(updatedRule, scope, sess.NumericUserID(), sess.ProfileID) &&
							timeRuleMatchesDevice(updatedBin, updatedRule, sess.NumericUserID(), sess.DeviceID, sess.ClientName, sess.DevicePlatform) {
							_ = cl.MessageSessionTitled(ctx, sess.SessionID, msgTerms.ManagerRole, msg, viewer.UserID)
						}
					}
				}
			}
		}

		detail := fmt.Sprintf("Redeemed +%dm onto %q (remaining bank: %dm)", appliedDelta, updatedRule.Name, nextBal)
		_ = s.recordAudit(st, store.AuditEntry{
			Timestamp:     now.UTC(),
			BinID:         freshBin.ID,
			ActorUserID:   viewer.UserID,
			ActorUsername: actorName,
			Action:        "time_bank.redeem",
			Target:        actorName,
			Detail:        detail,
		})

		s.dispatchBinWebhookEvent(ctx, freshBin.ID, WebhookEventTimeBank, tx.ID, 0, webhookMessage{
			Title:       fmt.Sprintf("%s Redeemed: %s", terms.TimeBank, actorName),
			Description: fmt.Sprintf("%s redeemed +%dm from their %s onto %q (%dm remaining).", actorName, appliedDelta, terms.TimeBank, updatedRule.Name, nextBal),
			Color:       0x3b82f6,
			Fields: []webhookField{
				{Name: "Member", Value: actorName, Inline: true},
				{Name: "Redeemed", Value: fmt.Sprintf("+%dm", appliedDelta), Inline: true},
				{Name: "Rule", Value: updatedRule.Name, Inline: true},
				{Name: "Remaining Bank", Value: fmt.Sprintf("%dm", nextBal), Inline: true},
			},
			Timestamp: now.UTC(),
		})
	}()
	if redeemErr != nil {
		return MemberHubView{}, redeemErr
	}

	hub, err := s.GetMemberHub(ctx, viewer)
	if err != nil {
		return MemberHubView{}, err
	}
	if hub.TimeBank != nil {
		hub.TimeBank.LastGrantedMinutes = appliedDelta
		hub.TimeBank.LastChargedMinutes = appliedDelta
		if hub.EffectivePolicy != nil && hub.EffectivePolicy.Status == PolicyStatusBlocked && !hub.EffectivePolicy.ExtraTimeHelps {
			hub.TimeBank.Caveat = hub.EffectivePolicy.ExtraTimeCaveat
		}
	}
	return hub, nil
}

func (s *Service) buildMemberHubTimeBank(st *store.Store, bin store.Bin, member siloclient.AdminUser, memberGroupID int64, actingProfileID string, isPrimaryProfile bool) *MemberHubTimeBankView {
	cfg := bin.TimeBankConfig
	uid := member.NumericID()
	bank := bin.TimeBanks[uid]

	bal := getEffectiveMemberBankBalance(bank, actingProfileID, isPrimaryProfile)
	txs := filterBankTransactionsForProfile(bank, actingProfileID, isPrimaryProfile)

	// F16: Filter eligible bank rules strictly against the verified acting
	// profile using the same ruleMatchesMemberViewer predicate as redemption.
	rules := st.ListTimeRules(bin.ID)
	eligible := eligibleTimeBankRulesForMember(rules, uid, memberGroupID, strings.TrimSpace(actingProfileID))
	ruleRefs := make([]MemberHubTimeBankRuleRef, 0, len(eligible))
	for _, r := range eligible {
		ruleRefs = append(ruleRefs, MemberHubTimeBankRuleRef{
			ID:   r.ID,
			Name: r.Name,
		})
	}

	return &MemberHubTimeBankView{
		Enabled:               cfg.Enabled,
		RolloverEnabled:       cfg.RolloverEnabled,
		MaxRolloverPerDayMins: cfg.MaxRolloverPerDayMins,
		MaxBankBalanceMins:    cfg.MaxBankBalanceMins,
		RedeemStepMins:        cfg.RedeemStepMins,
		BalanceMinutes:        bal,
		RewardNotePresets:     slices.Clone(store.NormalizeRewardNotePresets(cfg.RewardNotePresets)),
		Transactions:          txs,
		EligibleRules:         ruleRefs,
	}
}

func timeRuleScopeSpecificity(scopeKind string) int {
	switch scopeKind {
	case "user":
		return 3
	case "profile":
		return 2
	case "sub_group":
		return 1
	case "bin":
		return 0
	default:
		return -1
	}
}

func selectRolloverRuleForMember(rules []store.TimeRule, userID int, groupID int64) (store.TimeRule, bool) {
	var best store.TimeRule
	found := false
	for _, r := range rules {
		if !r.Enabled || r.DailyLimitMinutes <= 0 {
			continue
		}
		if !ruleMatchesMemberViewer(r, userID, groupID, "") {
			continue
		}
		if !found {
			best = r
			found = true
			continue
		}
		specCur := timeRuleScopeSpecificity(r.ScopeKind)
		specBest := timeRuleScopeSpecificity(best.ScopeKind)
		if specCur > specBest || (specCur == specBest && r.DailyLimitMinutes < best.DailyLimitMinutes) {
			best = r
		}
	}
	return best, found
}

// processScreenTimeBankRolloversLocked credits each Bin member's unused daily
// screen time from yesterday into their Screen-Time Bank (idempotently per date).
// Caller must hold s.lockBin(scope.bin.ID).
func (s *Service) processScreenTimeBankRolloversLocked(
	ctx context.Context,
	st *store.Store,
	cl *siloclient.Client,
	scope *binScope,
	sessions []siloclient.PlaybackSession,
	sessionsOK bool,
) {
	if st == nil || cl == nil || scope == nil {
		return
	}
	if !s.hasScope(ctx, siloclient.ScopeAdminMonitorRead) {
		return
	}
	bin, err := st.GetBin(scope.bin.ID)
	if err != nil {
		return
	}
	cfg := bin.TimeBankConfig
	if !cfg.Enabled || !cfg.RolloverEnabled || cfg.MaxRolloverPerDayMins <= 0 {
		return
	}

	rules := st.ListTimeRules(bin.ID)
	if len(rules) == 0 {
		return
	}

	// F17: Require live session visibility before finalizing rollover so sessions
	// still playing across midnight are never ignored when computing unused time.
	if !sessionsOK {
		ls, _, sErr := s.listSessionsByScope(ctx, cl)
		if sErr != nil {
			return
		}
		sessions = ls
		sessionsOK = true
	}

	now := s.now()
	maxBal := cfg.MaxBankBalanceMins
	if maxBal <= 0 {
		maxBal = 180
	}

	type rolloverAudit struct {
		username     string
		credit       int
		yesterdayKey string
		balanceAfter int
	}

	updatedBanks := make(map[int]store.MemberScreenTimeBank)
	var audits []rolloverAudit

	for _, member := range scope.members {
		uid := member.NumericID()
		gid := member.NumericGroupID()

		rule, ok := selectRolloverRuleForMember(rules, uid, gid)
		if !ok {
			continue
		}

		loc := loadRuleLocation(rule.Timezone)
		localNow := now.In(loc)
		todayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
		yesterdayStart := todayStart.AddDate(0, 0, -1)
		yesterdayEnd := todayStart
		yesterdayKey := yesterdayStart.Format("2006-01-02")

		bank := bin.TimeBanks[uid]
		if bank.LastRolloverDate >= yesterdayKey {
			continue
		}

		isYesterdayWeekend := yesterdayStart.Weekday() == time.Saturday || yesterdayStart.Weekday() == time.Sunday
		yesterdayLimit := rule.DailyLimitMinutes
		if isYesterdayWeekend && rule.WeekendLimitMinutes > 0 {
			yesterdayLimit = rule.WeekendLimitMinutes
		}
		if yesterdayLimit <= 0 {
			continue
		}

		profileFilter := ""
		if rule.ScopeKind == "profile" {
			profileFilter = rule.TargetProfileID
		}
		entries, hErr := cl.ListPlaybackHistory(ctx, uid, profileFilter, yesterdayStart)
		if hErr != nil {
			// F14/F17: Skip advancing LastRolloverDate when history fails or is
			// truncated so incomplete usage never locks in unearned credit.
			continue
		}

		historySessionIDs := make(map[string]bool, len(entries))
		var watchedSec float64
		for _, h := range entries {
			if h.NumericUserID() != uid {
				continue
			}
			if !ruleMatchesTarget(rule, scope, uid, h.ProfileID) {
				continue
			}
			if rule.EnforcementMode == "transcode_only" && h.NormalizedPlayMethod() != "transcode" {
				continue
			}
			if !timeRuleMatchesDevice(bin, rule, uid, derefTrim(h.DeviceID), derefTrim(h.ClientName), derefTrim(h.DevicePlatform)) {
				continue
			}
			endedAt, eErr := parseRFC3339Time(h.EndedAt)
			if eErr != nil || endedAt.Before(yesterdayStart) {
				continue
			}
			if h.SessionID != "" {
				historySessionIDs[h.SessionID] = true
			}
			watched := h.WatchedSeconds()
			if watched <= 0 {
				continue
			}
			startedAt, sErr := parseRFC3339Time(h.StartedAt)
			if sErr != nil {
				if !endedAt.Before(yesterdayEnd) {
					continue
				}
				watchedSec += watched
				continue
			}
			if !startedAt.Before(yesterdayEnd) {
				continue
			}
			effStart := startedAt
			if effStart.Before(yesterdayStart) {
				effStart = yesterdayStart
			}
			effEnd := endedAt
			if effEnd.After(yesterdayEnd) {
				effEnd = yesterdayEnd
			}
			if !effEnd.After(effStart) {
				continue
			}
			part := math.Min(watched, effEnd.Sub(effStart).Seconds())
			if part > 0 {
				watchedSec += part
			}
		}

		// F17: Account for live sessions that started before midnight and are
		// still playing across the midnight boundary. Within 12h of midnight,
		// defer finalizing yesterdayKey until the session finishes into history
		// so exact authoritative watch time is counted with zero unearned credit;
		// for long-lived sessions past 12h, clip live usage strictly to yesterday.
		deferForCrossMidnight := false
		for _, sess := range sessions {
			if sess.SessionID != "" && historySessionIDs[sess.SessionID] {
				continue
			}
			if sess.NumericUserID() != uid {
				continue
			}
			if !ruleMatchesTarget(rule, scope, uid, sess.ProfileID) {
				continue
			}
			if rule.EnforcementMode == "transcode_only" && !sess.IsTranscoding() {
				continue
			}
			if !timeRuleMatchesDevice(bin, rule, uid, sess.DeviceID, sess.ClientName, sess.DevicePlatform) {
				continue
			}
			startedAt, sErr := parseRFC3339Time(sess.StartedAt)
			spansYesterday := false
			if sErr == nil {
				spansYesterday = startedAt.Before(yesterdayEnd)
			} else if sess.PositionSeconds > now.Sub(yesterdayEnd).Seconds() {
				spansYesterday = true
			}
			if !spansYesterday {
				continue
			}
			if now.Sub(yesterdayEnd) < 12*time.Hour {
				deferForCrossMidnight = true
				break
			}
			effStart := startedAt
			if sErr != nil || effStart.Before(yesterdayStart) {
				effStart = yesterdayStart
			}
			yesterdaySpan := yesterdayEnd.Sub(effStart).Seconds()
			if yesterdaySpan > 0 {
				liveEst := liveSessionWatchedSeconds(sess, effStart, nil, yesterdayStart, yesterdayEnd)
				part := yesterdaySpan
				if liveEst > 0 && liveEst < part {
					part = liveEst
				}
				watchedSec += part
			}
		}
		if deferForCrossMidnight {
			continue
		}

		watchedMin := int(math.Round(watchedSec / 60.0))
		unused := yesterdayLimit - watchedMin
		if unused < 0 {
			unused = 0
		}

		room := maxBal - bank.BalanceMinutes
		if room < 0 {
			room = 0
		}
		credit := min(unused, cfg.MaxRolloverPerDayMins, room)

		bank.UserID = uid
		bank.Username = member.Username
		bank.LastRolloverDate = yesterdayKey
		if credit > 0 {
			bank.BalanceMinutes += credit
			tx := store.ScreenTimeBankTx{
				ID:             store.NewTimeBankTxID(),
				Timestamp:      now.UTC(),
				Kind:           store.TimeBankTxRollover,
				Minutes:        credit,
				BalanceAfter:   bank.BalanceMinutes,
				Note:           fmt.Sprintf("Unused time rollover from %s", yesterdayKey),
				ActorUsername:  "time-bank",
				TargetRuleID:   rule.ID,
				TargetRuleName: rule.Name,
			}
			bank.Transactions = append([]store.ScreenTimeBankTx{tx}, bank.Transactions...)
			if len(bank.Transactions) > maxTimeBankTxsPerMember {
				bank.Transactions = bank.Transactions[:maxTimeBankTxsPerMember]
			}
			audits = append(audits, rolloverAudit{
				username:     member.Username,
				credit:       credit,
				yesterdayKey: yesterdayKey,
				balanceAfter: bank.BalanceMinutes,
			})
		}
		updatedBanks[uid] = bank
	}

	if len(updatedBanks) == 0 {
		return
	}

	updatedBin, uErr := st.UpdateBin(bin.ID, func(p *store.Bin) error {
		if p.TimeBanks == nil {
			p.TimeBanks = make(map[int]store.MemberScreenTimeBank, len(updatedBanks))
		}
		for uid, bank := range updatedBanks {
			p.TimeBanks[uid] = bank
		}
		return nil
	})
	if uErr != nil {
		return
	}
	scope.bin = updatedBin

	for _, au := range audits {
		_ = s.recordAudit(st, store.AuditEntry{
			Timestamp:     now.UTC(),
			BinID:         bin.ID,
			ActorUsername: "time-bank",
			Action:        "time_bank.rollover",
			Target:        au.username,
			Detail:        fmt.Sprintf("Rolled over +%dm unused time from %s (balance: %dm)", au.credit, au.yesterdayKey, au.balanceAfter),
		})
	}
}
