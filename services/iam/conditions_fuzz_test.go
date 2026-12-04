package iam

import (
	"testing"
	"time"

	"cel.dev/cel-go/common/types"
	iamv1 "google.golang.org/api/iam/v1"
)

// FuzzCondition is #1311: an IAM Condition is CEL a setIamPolicy caller
// writes, evaluated on every access its binding could allow. Whatever the
// expression, resource and time: nothing panics; an expression
// setIamPolicy refuses never allows; a cached program decides as a fresh
// one did; and when the expression evaluates to a bool without error, its
// negation decides the other way.
func FuzzCondition(f *testing.F) {
	obj := "//storage.googleapis.com/projects/_/buckets/b/objects/logs/a.txt"
	now := time.Date(2026, 6, 1, 8, 30, 15, 250e6, time.UTC).Unix()
	for _, expr := range []string{
		`request.time < timestamp("2027-01-01T00:00:00Z")`,
		`resource.name.startsWith("projects/_/buckets/b/objects/logs/")`,
		`resource.type == "storage.googleapis.com/Bucket" || resource.name.endsWith(".txt")`,
		`!(resource.name.contains("logs")) && true`,
		`request.time > 5`,
		`resource.name.matches("^projects/_/buckets/b/objects/logs/[a-z]+\\.txt$")`,
		`resource.name.extract("/buckets/{name}/") == "b"`,
		`resource.type in ["storage.googleapis.com/Bucket", "storage.googleapis.com/Object"]`,
		`resource.matchTag("123/env", "prod")`,
		`api.getAttribute("iam.googleapis.com/modifiedGrantsByRole", []) == []`,
		`request.time.getHours("Europe/Berlin") == 10`,
		`request.time - duration("3600s") < timestamp("2026-06-01T08:00:00Z")`,
		`request.time < timestamp("not a time")`,
		`[1].exists(x, x == 1)`,
		`resource.name.startsWith(`,
		`resource.name`,
		``,
	} {
		f.Add(expr, obj, now)
	}
	f.Add(`resource.service == ""`, "/projects/p", int64(0))
	f.Add(`resource.type == "y"`, "//h/ies/x", int64(-62135596800))
	f.Fuzz(func(t *testing.T, expr, resource string, unix int64) {
		defer condPrograms.Clear() // a fuzzing run compiles too many to keep
		at := time.Unix(unix, 0).UTC()
		c := &iamv1.Expr{Title: "fuzz", Expression: expr}
		got := evalCondition(c, resource, at)
		if again := evalCondition(c, resource, at); again != got {
			t.Fatalf("%q: decided %v, then %v from the cached program", expr, got, again)
		}
		if validateCondition(c) != nil {
			if got {
				t.Fatalf("%q: setIamPolicy refuses it, but it allows", expr)
			}
			return
		}
		p, err := compileCondition(expr)
		if err != nil {
			t.Fatalf("%q: validated, then failed to compile: %v", expr, err)
		}
		v, _, err := p.Eval(conditionVars(resource, at))
		if err != nil || (v != types.True && v != types.False) {
			if got {
				t.Fatalf("%q = %v, %v: an evaluation error allows", expr, v, err)
			}
			return
		}
		// Line breaks keep a trailing // comment inside the parentheses.
		// Wrapping may pass a parser limit, which is no fault of expr.
		neg := &iamv1.Expr{Expression: "!(\n" + expr + "\n)"}
		if _, err := compileCondition(neg.Expression); err != nil {
			return
		}
		if not := evalCondition(neg, resource, at); not == got {
			t.Fatalf("%q decides %v, and so does its negation", expr, got)
		}
	})
}
