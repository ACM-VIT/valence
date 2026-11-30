package submissions

import "github.com/ACM-VIT/valence/gen/go/db"

var forward = map[db.SubmissionStatus]db.SubmissionStatus{
	db.SubmissionStatusLeased:    db.SubmissionStatusCompiling,
	db.SubmissionStatusCompiling: db.SubmissionStatusRunning,
	db.SubmissionStatusRunning:   db.SubmissionStatusChecking,
	db.SubmissionStatusChecking:  db.SubmissionStatusRunning,
}

func CanTransition(from, to db.SubmissionStatus) bool {
	// A newer queue generation may reclaim an attempt that is still leased.
	if from == db.SubmissionStatusFinalized || (from == to && to != db.SubmissionStatusLeased) {
		return false
	}
	switch to {
	case db.SubmissionStatusLeased:
		return true
	case db.SubmissionStatusRetryableError, db.SubmissionStatusFinalized:
		return from != db.SubmissionStatusQueued
	}
	next, ok := forward[from]
	return ok && next == to
}
