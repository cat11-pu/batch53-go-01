package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch53-go-safety-b-01"
)

func TestLexTokenizesSimpleSelect(t *testing.T) {
	toks, err := impl.Lex("SELECT 1 FROM t WHERE id = ?")
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	want := []struct {
		kind impl.TokenKind
		text string
		off  int
	}{
		{impl.TokenWord, "SELECT", 0},
		{impl.TokenNumber, "1", 7},
		{impl.TokenWord, "FROM", 9},
		{impl.TokenWord, "t", 14},
		{impl.TokenWord, "WHERE", 16},
		{impl.TokenWord, "id", 22},
		{impl.TokenPunct, "=", 25},
		{impl.TokenParam, "?", 27},
	}
	if len(toks) != len(want) {
		t.Fatalf("token count = %d, want %d", len(toks), len(want))
	}
	for i := range want {
		if toks[i].Kind != want[i].kind || toks[i].Text != want[i].text || toks[i].Offset != want[i].off {
			t.Fatalf("token %d = {%v %q %d}, want {%v %q %d}",
				i, toks[i].Kind, toks[i].Text, toks[i].Offset,
				want[i].kind, want[i].text, want[i].off)
		}
	}
}

func TestAuditClassifiesPureLiteral(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(64))
	st, err := a.Audit("SELECT 1")
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if st.Grade != impl.GradeLiteral {
		t.Fatalf("grade = %v, want literal", st.Grade)
	}
	if st.Placeholders != 0 || st.Variables != 0 {
		t.Fatalf("counts = %d placeholders / %d variables, want 0/0", st.Placeholders, st.Variables)
	}
	if st.Key == "" {
		t.Fatalf("statement key must not be empty")
	}
	if st.Truncated {
		t.Fatalf("literal statement must not be truncated")
	}
}

func TestAuditClassifiesParameterizedWithQuestionMarks(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(64))
	st, err := a.Audit("SELECT * FROM t WHERE id = ? AND name = ?")
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if st.Grade != impl.GradeParameterized {
		t.Fatalf("grade = %v, want parameterized", st.Grade)
	}
	if st.Placeholders != 2 {
		t.Fatalf("placeholders = %d, want 2", st.Placeholders)
	}
	if st.Variables != 0 {
		t.Fatalf("variables = %d, want 0", st.Variables)
	}
}

func TestAuditCountsEachDollarOccurrence(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(64))
	st, err := a.Audit("SELECT * FROM t WHERE a = $1 OR b = $1")
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if st.Grade != impl.GradeParameterized {
		t.Fatalf("grade = %v, want parameterized", st.Grade)
	}
	if st.Placeholders != 2 {
		t.Fatalf("placeholders = %d, want 2 repeated occurrences", st.Placeholders)
	}
}

func TestAuditClassifiesUnboundVariables(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(64))
	st, err := a.Audit("SELECT * FROM t WHERE a = @id OR b = @name OR c = @id")
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if st.Grade != impl.GradeUnboundDynamic {
		t.Fatalf("grade = %v, want unbound dynamic", st.Grade)
	}
	if st.Variables != 2 {
		t.Fatalf("variables = %d, want 2 distinct names", st.Variables)
	}
	if st.Placeholders != 0 {
		t.Fatalf("placeholders = %d, want 0", st.Placeholders)
	}
}

func TestAuditClassifiesConstantConcat(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(64))
	st, err := a.Audit("SELECT 'a' || 'b' AS v")
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if st.Grade != impl.GradeConstantConcat {
		t.Fatalf("grade = %v, want constant concat", st.Grade)
	}
	if st.Placeholders != 0 || st.Variables != 0 {
		t.Fatalf("counts = %d/%d, want 0/0", st.Placeholders, st.Variables)
	}
}

func TestAuditTruncatesOverTokenBudget(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(3))
	st, err := a.Audit("SELECT a , b , c FROM t WHERE x = ?")
	if !errors.Is(err, impl.ErrTokenBudget) {
		t.Fatalf("want ErrTokenBudget, got %v", err)
	}
	if !st.Truncated {
		t.Fatalf("truncated flag must be set")
	}
	if len(st.Tokens) != 3 {
		t.Fatalf("token count = %d, want 3 kept tokens", len(st.Tokens))
	}
	if st.Grade != impl.Grade(0) {
		t.Fatalf("grade = %v, want zero grade on truncation", st.Grade)
	}
}

func TestBindRewritesToNumberedPlaceholders(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(64))
	st, err := a.Audit("SELECT * FROM t WHERE a = ? AND b = ?")
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	b, err := a.Bind(st, []any{7, "x"})
	if err != nil {
		t.Fatalf("bind: %v", err)
	}
	if b.Query != "SELECT * FROM t WHERE a = $1 AND b = $2" {
		t.Fatalf("query = %q", b.Query)
	}
	if b.Used != 2 || len(b.Args) != 2 {
		t.Fatalf("used = %d args = %d, want 2/2", b.Used, len(b.Args))
	}
	if b.Args[0] != 7 || b.Args[1] != "x" {
		t.Fatalf("args = %v, want [7 x]", b.Args)
	}
	if b.Key != st.Key {
		t.Fatalf("key = %q, want %q", b.Key, st.Key)
	}
}

func TestBindRejectsArgumentCountMismatch(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(64))
	st, err := a.Audit("SELECT * FROM t WHERE a = ? AND b = ?")
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if _, err := a.Bind(st, []any{1}); !errors.Is(err, impl.ErrArgCount) {
		t.Fatalf("want ErrArgCount, got %v", err)
	}
}

func TestBindRejectsUnboundVariable(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(64))
	st, err := a.Audit("SELECT * FROM t WHERE a = @id")
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if _, err := a.Bind(st, []any{1}); !errors.Is(err, impl.ErrUnboundVariable) {
		t.Fatalf("want ErrUnboundVariable, got %v", err)
	}
}

func TestBindRejectsMixedPlaceholderStyles(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(64))
	st, err := a.Audit("SELECT * FROM t WHERE a = ? AND b = $1")
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	if _, err := a.Bind(st, []any{1, 2}); !errors.Is(err, impl.ErrMixedPlaceholders) {
		t.Fatalf("want ErrMixedPlaceholders, got %v", err)
	}
}

func TestRewriteConvertsVariablesToBinds(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(64))
	st, err := a.Audit("SELECT * FROM t WHERE x = @id AND y = @name")
	if err != nil {
		t.Fatalf("audit: %v", err)
	}
	out, err := a.Rewrite(st)
	if err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	if out != "SELECT * FROM t WHERE x = ? AND y = ?" {
		t.Fatalf("rewritten = %q", out)
	}
}

func TestSplitThenAuditAllPreservesSourceOrder(t *testing.T) {
	parts, err := impl.Split("SELECT 1; SELECT 2 ;")
	if err != nil {
		t.Fatalf("split: %v", err)
	}
	if len(parts) != 2 {
		t.Fatalf("parts = %d, want 2", len(parts))
	}
	if parts[0] != "SELECT 1" || parts[1] != "SELECT 2" {
		t.Fatalf("parts = %q, want trimmed statements", parts)
	}
	a := impl.NewAuditor(impl.WithMaxTokens(64))
	first, err := a.Audit(parts[0])
	if err != nil {
		t.Fatalf("audit first: %v", err)
	}
	second, err := a.Audit(parts[1])
	if err != nil {
		t.Fatalf("audit second: %v", err)
	}
	vs, err := a.AuditAll([]impl.SQLStatement{first, second})
	if err != nil {
		t.Fatalf("audit all: %v", err)
	}
	if len(vs) != 2 {
		t.Fatalf("verdicts = %d, want 2", len(vs))
	}
	if vs[0].Key != first.Key || vs[1].Key != second.Key {
		t.Fatalf("verdict order not preserved: %q / %q", vs[0].Key, vs[1].Key)
	}
	if vs[0].Grade != impl.GradeLiteral || vs[1].Grade != impl.GradeLiteral {
		t.Fatalf("grades = %v / %v, want literal", vs[0].Grade, vs[1].Grade)
	}
}

func TestRegisterKeepsFirstSeenGradeAndSnapshotRestores(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(32))
	base := impl.SQLStatement{Key: "stmt-1", Src: "SELECT 1", Grade: impl.GradeLiteral}
	first, err := a.Register(base)
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	if first != impl.GradeLiteral {
		t.Fatalf("registered grade = %v, want literal", first)
	}
	later := impl.SQLStatement{Key: "stmt-1", Src: "SELECT * FROM t WHERE id = ?", Grade: impl.GradeParameterized}
	again, err := a.Register(later)
	if err != nil {
		t.Fatalf("register second: %v", err)
	}
	if again != impl.GradeLiteral {
		t.Fatalf("second register returned %v, want first seen literal", again)
	}
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Statements != 1 {
		t.Fatalf("statements = %d, want 1", snap.Statements)
	}
	if len(snap.GradeCounts) != 1 || snap.GradeCounts[impl.GradeLiteral] != 1 {
		t.Fatalf("grade counts = %v, want one literal entry", snap.GradeCounts)
	}
	b := impl.NewAuditor(impl.WithMaxTokens(4))
	if err := b.Restore(snap); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, err := b.Snapshot()
	if err != nil {
		t.Fatalf("snapshot after restore: %v", err)
	}
	if got.MaxTokens != 32 || got.Statements != 1 || got.Cursor != snap.Cursor {
		t.Fatalf("restored state = %+v, want maxTokens 32 statements 1", got)
	}
	if got.GradeCounts[impl.GradeLiteral] != 1 {
		t.Fatalf("restored grade counts = %v", got.GradeCounts)
	}
}

func TestConcurrentAuditRegistersKeyOnce(t *testing.T) {
	a := impl.NewAuditor(impl.WithMaxTokens(64))
	src := "SELECT * FROM t WHERE id = ?"
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := a.Audit(src); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent audit: %v", err)
	}
	snap, err := a.Snapshot()
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	if snap.Statements != 1 {
		t.Fatalf("statements = %d, want 1 for one key", snap.Statements)
	}
	total := 0
	for _, c := range snap.GradeCounts {
		total += c
	}
	if total != 1 {
		t.Fatalf("grade count sum = %d, want 1", total)
	}
}
