package inventory

import (
	"fmt"
	"time"
)

const day = 24 * time.Hour

// Activity thresholds, measured by LastActivity.
const (
	quietAfter       = 90 * day  // no longer 🟢
	goingStaleAfter  = 274 * day // 🟠, nine months: stale within three
	staleAfter       = 365 * day // 🔴: stale, an archive candidate
	archiveAfter     = 730 * day // stale long enough to archive
	popularStars     = 25        // archive with a note in the README first
	botsKeepAliveGap = 90 * day  // pushes this much newer than the activity are bots
)

// LastActivity returns when a person last worked on the repository: the
// newer of the last human commit on the default branch and the latest
// release. Pushes to other branches, Dependabot's for instance, do not
// count, and neither do bot commits. A repository whose last 100 commits
// are all by bots has no human activity as far as this goes.
//
// Snapshots taken before these fields existed have no LastCommitAt; for
// them, and for empty repositories, it falls back to PushedAt.
func (r Repository) LastActivity() time.Time {
	if r.LastCommitAt.IsZero() {
		return r.PushedAt
	}
	last := r.LastHumanCommitAt
	if r.LatestReleaseAt.After(last) {
		last = r.LatestReleaseAt
	}
	return last
}

// keptAliveByBots reports whether the repository looks busy only because of
// bots: it was pushed to well after the last human activity.
func keptAliveByBots(r Repository) bool {
	if r.LastCommitAt.IsZero() {
		return false
	}
	return r.PushedAt.Sub(r.LastActivity()) > botsKeepAliveGap
}

// activityIcon grades the time since the last activity.
func activityIcon(r Repository, now time.Time) string {
	switch age := now.Sub(r.LastActivity()); {
	case age < quietAfter:
		return "🟢"
	case age < goingStaleAfter:
		return "🟡"
	case age < staleAfter:
		return "🟠"
	default:
		return "🔴"
	}
}

// activityCell renders a repository's activity for a table: "🟢 2 weeks",
// "🔴 Sep 2023 🤖". Recent activity reads as an age, old activity as a
// month, and a robot marks repositories only bots still push to.
func activityCell(r Repository, now time.Time) string {
	last := r.LastActivity()
	var when string
	switch {
	case last.IsZero():
		when = "never"
	case now.Sub(last) < staleAfter:
		when = ageWords(now.Sub(last))
	default:
		when = last.Format("Jan 2006")
	}
	cell := activityIcon(r, now) + " " + when
	if keptAliveByBots(r) {
		cell += " 🤖"
	}
	return cell
}

// ageWords renders a duration in the largest unit that fits: "today", "3 days",
// "5 weeks", "7 months".
func ageWords(d time.Duration) string {
	days := int(d / day)
	switch {
	case days < 1:
		return "today"
	case days < 14:
		return plural(days, "day", "days")
	case days < 60:
		return plural(days/7, "week", "weeks")
	default:
		return plural(days*12/365, "month", "months")
	}
}

// monthsSince renders the time since the last activity in whole months,
// for lists: "10 months".
func monthsSince(r Repository, now time.Time) string {
	return fmt.Sprintf("%d months", int(now.Sub(r.LastActivity())/day)*12/365)
}
