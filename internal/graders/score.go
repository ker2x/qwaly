// Package graders holds the deterministic answer checkers for every suite
// category. No model or external service is involved in scoring.
//
// score.go defines the Result type and dispatches each suite category to its
// checker.
package graders

import (
	"strconv"

	"qwaly/internal/suite"
)

// Result is the outcome of grading one reply.
type Result struct {
	Ok           bool
	Parsed       string // what the grader read out of the reply, for the report
	Labeled      bool   // the reply contained an "Answer:" line at all
	Detail       string // extra report text (follow rule summary)
	GradeCorrect int    // graded categories: steps or people answered right
	GradeTotal   int    // graded categories: steps or people asked for
	LongCorrect  int    // long-context: animal codes found
	LongTotal    int    // long-context: animal codes asked for
	LongStale    int    // long-context: codes quoted from before a correction
}

// Score grades one item's reply with the checker for its category.
func Score(item suite.Item, reply string) Result {
	switch item.Category {
	case "qa", "tokenizer":
		return Result{Ok: ScoreQa(item.Accept, item.Mode, reply)}
	case "reason":
		ok, parsed, labeled := ScoreReason(item.ExpectedFirst, item.ExpectedSecond, reply)
		return Result{Ok: ok, Parsed: parsed, Labeled: labeled}
	case "arith":
		if item.ExpectedNum == nil {
			return Result{}
		}
		ok, parsed, labeled, gc, gt := ScoreArith(*item.ExpectedNum, item.ExpectedSteps, reply)
		return Result{Ok: ok, Parsed: parsed, Labeled: labeled, GradeCorrect: gc, GradeTotal: gt}
	case "track":
		ok, parsed, labeled, gc, gt := ScoreTrack(item.People, item.Track, reply)
		return Result{Ok: ok, Parsed: parsed, Labeled: labeled, GradeCorrect: gc, GradeTotal: gt}
	case "gsm8k":
		if item.ExpectedFloat == nil {
			return Result{}
		}
		ok, parsed, labeled := ScoreSingle(*item.ExpectedFloat, reply)
		return Result{Ok: ok, Parsed: parsed, Labeled: labeled}
	case "mmlupro":
		ok, parsed, labeled := ScoreMmlu(item.ExpectedLetter, reply)
		return Result{Ok: ok, Parsed: parsed, Labeled: labeled}
	case "math500":
		ok, parsed, labeled := ScoreMath(item.ExpectedLatex, reply)
		return Result{Ok: ok, Parsed: parsed, Labeled: labeled}
	case "follow":
		ok, _, detail := ScoreFollow(item.Rules, reply)
		return Result{Ok: ok, Detail: detail}
	case "long":
		ok, correct, total, stale := ScoreLong(item.Facts, reply)
		detail := strconv.Itoa(correct) + "/" + strconv.Itoa(total) + " keys"
		if stale > 0 {
			detail += ", " + strconv.Itoa(stale) + " stale"
		}
		return Result{Ok: ok, LongCorrect: correct, LongTotal: total, LongStale: stale, Detail: detail}
	default:
		return Result{}
	}
}
