package calculator

import (
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func testEngine(dir string) *Engine {
	return NewEngine(dir, CalculatorFormat{Grouping: "auto", DecimalPlaces: 4})
}

func TestCalculatorPrecisionAndErrors(t *testing.T) {
	for _, tc := range []struct {
		expression string
		want       CalculationValue
	}{
		{"-42", CalculationValue{Value: "-42"}},
		{"1 / 8", CalculationValue{Value: "0.125"}},
		{"(1 / 3) * 3", CalculationValue{Value: "1"}},
		{"2 / 3", CalculationValue{Value: "0.6667", Approximate: true}},
		{"-0.00005", CalculationValue{Value: "-0.0001", Approximate: true}},
		{"-0.00004", CalculationValue{Value: "0", Approximate: true}},
		{"9999.99995", CalculationValue{Value: "10000", Approximate: true}},
	} {
		if got, err := Evaluate(tc.expression, false); err != nil || got != tc.want {
			t.Errorf("%q: got %+v, %v; want %+v", tc.expression, got, err, tc.want)
		}
	}
	if _, err := Evaluate("1/(2-2)", false); !errors.Is(err, ErrDivisionByZero) {
		t.Fatalf("division by zero: %v", err)
	}
	if _, err := Evaluate(strings.Repeat("(", 257), false); !errors.Is(err, ErrCalculationTooLong) {
		t.Fatalf("long expression: %v", err)
	}
}

func TestCalculatorHistoryPersistsConcurrentCommits(t *testing.T) {
	dir := t.TempDir()
	e := testEngine(dir)
	if got, err := e.Preview("1 / 3", nil); err != nil || got == nil || got.Value != "0.3333" {
		t.Fatalf("preview: %+v, %v", got, err)
	}
	if _, err := e.Commit("1 / 0"); !errors.Is(err, ErrDivisionByZero) {
		t.Fatalf("invalid commit: %v", err)
	}
	if history, err := e.History(); err != nil || len(history) != 0 {
		t.Fatalf("preview or invalid commit changed history: %+v, %v", history, err)
	}
	var wg sync.WaitGroup
	for _, expression := range []string{"11851-64", "1 / 3", "12345678+1"} {
		wg.Go(func() {
			if _, err := e.Commit(expression); err != nil {
				t.Errorf("commit %q: %v", expression, err)
			}
		})
	}
	wg.Wait()
	reopened := testEngine(dir)
	history, err := reopened.History()
	if err != nil || len(history) != 3 {
		t.Fatalf("reloaded history: %+v, %v", history, err)
	}
	if _, err := reopened.Commit(history[0].Expression); err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.History(); err != nil || len(got) != 3 {
		t.Fatalf("repeating the latest calculation should reuse its entry: %+v, %v", got, err)
	}
	edited, err := reopened.Update(history[1].CreatedAt, "4 / 3")
	if err != nil || edited.Result.Value != "1.3333" || !edited.CreatedAt.Equal(history[1].CreatedAt) {
		t.Fatalf("update changed the record identity or failed to calculate: %+v, %v", edited, err)
	}
	if got, err := e.History(); err != nil || len(got) != 3 || got[1] != edited || got[0] != history[0] || got[2] != history[2] {
		t.Fatalf("updated record must stay in its original position: %+v, %v", got, err)
	}
	if err := reopened.ClearHistory(); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.Update(edited.CreatedAt, "1+2"); err == nil {
		t.Fatal("updating a cleared record must fail")
	}
	if history, err := e.History(); err != nil || history == nil || len(history) != 0 {
		t.Fatalf("cleared history: %+v, %v", history, err)
	}
}

func TestCalculatorWritersSerializeAcrossInstances(t *testing.T) {
	dir := t.TempDir()
	first, second := testEngine(dir), testEngine(dir)
	if _, err := first.Commit("1"); err != nil {
		t.Fatal(err)
	}
	entry, err := first.Commit("#1+1")
	if err != nil {
		t.Fatal(err)
	}
	readingDone := make(chan struct{})
	release := make(chan struct{})
	editDone := make(chan error, 1)
	go func() {
		_, err := first.saveCalculation("#1+3", entry.CreatedAt, func(CalculationValue) {
			close(readingDone)
			<-release
		}, false)
		editDone <- err
	}()
	select {
	case <-readingDone:
	case err := <-editDone:
		t.Fatalf("edit did not acquire the store: %v", err)
	}
	appendDone := make(chan error, 1)
	go func() {
		_, err := second.Save("2+3", nil)
		appendDone <- err
	}()
	select {
	case err := <-appendDone:
		close(release)
		<-editDone
		t.Fatalf("append completed while another instance was editing: %v", err)
	case <-time.After(75 * time.Millisecond):
		close(release)
	}
	if err := <-editDone; err != nil {
		t.Fatal(err)
	}
	if err := <-appendDone; err != nil {
		t.Fatal(err)
	}
	history, err := first.History()
	if err != nil || len(history) != 3 || history[0].Expression != "2+3" || history[1].Expression != "#1+3" {
		t.Fatalf("both writes must survive: %+v, %v", history, err)
	}
}

func TestCalculatorUnlinkedAnswerPrecedesWaitingForWriter(t *testing.T) {
	dir := t.TempDir()
	first, second := testEngine(dir), testEngine(dir)
	unlock, err := first.lockWrite()
	if err != nil {
		t.Fatal(err)
	}
	shown := make(chan CalculationValue, 1)
	saved := make(chan error, 1)
	go func() {
		_, err := second.save("5+7", nil, func(value CalculationValue) { shown <- value })
		saved <- err
	}()
	select {
	case value := <-shown:
		if value.Value != "12" {
			unlock()
			t.Fatalf("wrong first answer: %+v", value)
		}
	case <-time.After(time.Second):
		unlock()
		t.Fatal("answer waited for another writer")
	}
	unlock()
	if err := <-saved; err != nil {
		t.Fatal(err)
	}
}

func TestCalculatorExplicitSavesAppendIdenticalRows(t *testing.T) {
	e := testEngine(t.TempDir())
	first, err := e.Save("1+2", nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := e.Save("1+2", nil)
	if err != nil || len(second.Sheet.History) != 2 || second.Entry.CreatedAt.Equal(first.Entry.CreatedAt) {
		t.Fatalf("explicit repeat did not append a row: %+v, %v", second, err)
	}
}

func TestCalculatorRejectsMovedReferenceBeforeAnswer(t *testing.T) {
	dir := t.TempDir()
	first, second := testEngine(dir), testEngine(dir)
	var sources []CalculationEntry
	for _, expression := range []string{"10", "20", "30"} {
		entry, err := first.Commit(expression)
		if err != nil {
			t.Fatal(err)
		}
		sources = append(sources, entry)
	}
	binding := map[string]string{"#2": sources[1].CreatedAt.Format(time.RFC3339Nano)}
	if saved, err := first.Save("#2+1", nil, binding); err != nil || saved.Entry.Result.Value != "21" {
		t.Fatalf("same ordinal should survive appends: %+v, %v", saved.Entry, err)
	}
	if _, err := second.DeleteRow(sources[0].CreatedAt); err != nil {
		t.Fatal(err)
	}
	_, err := first.save("#2+1", nil, func(CalculationValue) {
		t.Error("stale reference published a different answer")
	}, binding)
	if !errors.Is(err, ErrCalculationHistoryChanged) {
		t.Fatalf("stale reference was not rejected: %v", err)
	}
}

func TestCalculatorHistoryRejectsMissingRowIdentity(t *testing.T) {
	e := testEngine(t.TempDir())
	data := []byte("[null]\n")
	if err := os.WriteFile(e.historyPath(), data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Sheet(); err == nil {
		t.Fatal("history exposed an entry without an identity")
	}
	if _, err := e.Save("1+1", nil); err == nil {
		t.Fatal("save rewrote damaged history")
	}
	if got, err := os.ReadFile(e.historyPath()); err != nil || !slices.Equal(got, data) {
		t.Fatalf("original history changed: %q, %v", got, err)
	}
}

func TestCalculatorLinksPreservePrecisionAndRecalculate(t *testing.T) {
	dir := t.TempDir()
	e := testEngine(dir)
	source, err := e.Commit("1 / 3")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ expression, want string }{
		{"#1 * 3", "1"},
		{"#2 + #1 * 6", "3"},
		{"-#3", "-3"},
	} {
		if entry, err := e.Commit(tc.expression); err != nil || entry.Result.Value != tc.want {
			t.Fatalf("%s: %+v, %v; want %s", tc.expression, entry, err, tc.want)
		}
	}
	if _, err := e.Update(source.CreatedAt, "#2"); !errors.Is(err, ErrCalculationReference) {
		t.Fatalf("forward reference: %v", err)
	}
	if _, err := e.Update(source.CreatedAt, "2 / 3"); err != nil {
		t.Fatal(err)
	}
	reopened := testEngine(dir)
	history, err := reopened.History()
	if err != nil || len(history) != 4 || history[0].Result.Value != "-6" ||
		history[1].Result.Value != "6" || history[2].Result.Value != "2" ||
		!history[3].CreatedAt.Equal(source.CreatedAt) {
		t.Fatalf("reopened linked history: %+v, %v", history, err)
	}
	if got, err := reopened.Preview("#1 * 3", nil); err != nil || got == nil || got.Value != "2" {
		t.Fatalf("linked preview: %+v, %v", got, err)
	}
	if got, err := reopened.Preview("#2", &source.CreatedAt); err != nil || got != nil {
		t.Fatalf("preview allowed a forward reference: %+v, %v", got, err)
	}
}

func TestCalculatorEditPreviewRecalculatesWithoutSaving(t *testing.T) {
	e := testEngine(t.TempDir())
	for _, expression := range []string{"2+2", "1/3", "#2*3", "#3+1", "#1+4"} {
		if _, err := e.Commit(expression); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.SaveFormat(CalculatorFormat{Grouping: "none", DecimalPlaces: 2}); err != nil {
		t.Fatal(err)
	}
	saved, err := e.History()
	if err != nil || len(saved) != 5 {
		t.Fatalf("saved history = %+v, %v", saved, err)
	}
	preview, err := e.PreviewEdit(saved[3].CreatedAt, "2/3")
	if err != nil || len(preview) != 4 || preview[3].Result.Value != "0.67" ||
		preview[2].Result.Value != "2" || preview[1].Result.Value != "3" || preview[0].Result.Value != "8" {
		t.Fatalf("edited preview = %+v, %v", preview, err)
	}
	preview, err = e.PreviewEdit(saved[3].CreatedAt, "2/")
	if err != nil || len(preview) != 4 || preview[3].Error != ErrInvalidCalculation.Error() ||
		preview[2].Error != ErrCalculationDependency.Error() || preview[1].Error != ErrCalculationDependency.Error() || preview[0].Result.Value != "8" {
		t.Fatalf("incomplete preview = %+v, %v", preview, err)
	}
	after, err := e.History()
	if err != nil || !slices.Equal(saved, after) {
		t.Fatalf("preview changed saved history: %+v, %v", after, err)
	}
}

func TestCalculatorSaveReturnsUpdatedSheet(t *testing.T) {
	e := testEngine(t.TempDir())
	format := CalculatorFormat{Grouping: "none", DecimalPlaces: 2}
	if err := e.SaveFormat(format); err != nil {
		t.Fatal(err)
	}
	first, err := e.Save("1/3", nil)
	if err != nil || first.Entry.Result.Value != "0.33" || first.Sheet.Format != format ||
		!slices.Equal(first.Sheet.History, []CalculationEntry{first.Entry}) {
		t.Fatalf("initial save: %+v, %v", first, err)
	}
	if _, err := e.Save("#1*3", nil); err != nil {
		t.Fatal(err)
	}
	updated, err := e.Save("2/3", &first.Entry.CreatedAt)
	if err != nil || updated.Entry.Result.Value != "0.67" || len(updated.Sheet.History) != 2 ||
		updated.Sheet.History[0].Result.Value != "2" || updated.Sheet.History[1] != updated.Entry {
		t.Fatalf("edited save: %+v, %v", updated, err)
	}
	sheet, err := e.Sheet()
	if err != nil || !slices.Equal(sheet.History, updated.Sheet.History) {
		t.Fatalf("saved sheet: %+v, %v", sheet, err)
	}
}

func TestCalculatorReportsAnswerBeforeWritingHistory(t *testing.T) {
	e := testEngine(t.TempDir())
	var shown []CalculationValue
	saved, err := e.saveCalculation("1/3", time.Time{}, func(value CalculationValue) {
		if _, err := os.Stat(e.historyPath()); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("history was already written: %v", err)
		}
		shown = append(shown, value)
	}, false)
	if err != nil || !slices.Equal(shown, []CalculationValue{saved.entry.Result}) || saved.entry.Result.Value != "0.3333" {
		t.Fatalf("shown = %+v, saved = %+v, error = %v", shown, saved.entry, err)
	}
	if _, err := e.saveCalculation("1/0", time.Time{}, func(CalculationValue) {
		t.Error("invalid expression reported an answer")
	}, false); !errors.Is(err, ErrDivisionByZero) {
		t.Fatalf("invalid save: %v", err)
	}
}

func TestCalculatorDeleteResultKeepsExpressionAndReferenceIdentity(t *testing.T) {
	dir := t.TempDir()
	e := testEngine(dir)
	source, err := e.Commit("2*(3+4)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Commit("#1+1"); err != nil {
		t.Fatal(err)
	}
	removed, err := e.DeleteResult(source.CreatedAt)
	if err != nil || len(removed.History) != 2 || !removed.History[1].Pending ||
		removed.History[1].Expression != source.Expression || !removed.History[1].CreatedAt.Equal(source.CreatedAt) ||
		removed.History[0].Error != ErrCalculationDependency.Error() {
		t.Fatalf("removed result: %+v, %v", removed, err)
	}
	reopened := testEngine(dir)
	if _, err := reopened.Commit("#1+5"); !errors.Is(err, ErrCalculationDependency) {
		t.Fatalf("reference to removed result = %v", err)
	}
	saved, err := reopened.Save(source.Expression, &source.CreatedAt)
	if err != nil || saved.Entry.Pending || saved.Sheet.History[0].Result.Value != "15" || saved.Sheet.History[0].Error != "" {
		t.Fatalf("recalculated result: %+v, %v", saved, err)
	}
}

func TestCalculatorDeleteEqualityJoinsExpressionAndDisplayedAnswer(t *testing.T) {
	for _, test := range []struct {
		expression string
		joined     string
	}{
		{"1+2", "1+23"},
		{"1/3", "1/30.33"},
	} {
		t.Run(test.expression, func(t *testing.T) {
			dir := t.TempDir()
			e := testEngine(dir)
			if err := e.SaveFormat(CalculatorFormat{Grouping: "auto", DecimalPlaces: 2}); err != nil {
				t.Fatal(err)
			}
			source, err := e.Commit(test.expression)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.Commit("#1+1"); err != nil {
				t.Fatal(err)
			}
			if _, err := e.DeleteEquality(source.CreatedAt, "99"); !errors.Is(err, ErrCalculationHistoryChanged) {
				t.Fatalf("equality deletion accepted a stale displayed answer: %v", err)
			}
			removed, err := e.DeleteEquality(source.CreatedAt)
			if err != nil {
				t.Fatal(err)
			}
			want := CalculationEntry{Expression: test.joined, CreatedAt: source.CreatedAt, Pending: true}
			if len(removed.History) != 2 || removed.History[1] != want || removed.History[0].Error != ErrCalculationDependency.Error() {
				t.Fatalf("removed equality: %+v", removed.History)
			}
			reopened := testEngine(dir)
			saved, err := reopened.Save(test.joined, &source.CreatedAt)
			if err != nil || saved.Entry.Pending || saved.Sheet.History[0].Error != "" {
				t.Fatalf("recalculated joined expression: %+v, %v", saved, err)
			}
		})
	}
}

func TestCalculatorDeleteEqualityPreservesTrailingReference(t *testing.T) {
	e := testEngine(t.TempDir())
	if _, err := e.Commit("1+1"); err != nil {
		t.Fatal(err)
	}
	linked, err := e.Commit("2+#1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.DeleteEquality(linked.CreatedAt, "4"); !errors.Is(err, ErrCalculationReferenceMerge) {
		t.Fatalf("wanted explicit reference-merge failure, got %v", err)
	}
	if rows, err := e.History(); err != nil || len(rows) != 2 || rows[0] != linked {
		t.Fatalf("failed deletion modified linked history: %+v, %v", rows, err)
	}
}

func TestCalculatorDeleteRowRemapsReferences(t *testing.T) {
	dir := t.TempDir()
	e := testEngine(dir)
	var entries []CalculationEntry
	for _, expression := range []string{"7", "10", "#1+1", "#2+2", "#3+1"} {
		entry, err := e.Commit(expression)
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, entry)
	}
	sheet, err := e.DeleteRow(entries[1].CreatedAt)
	if err != nil || len(sheet.History) != 4 {
		t.Fatalf("deleted row: %+v, %v", sheet, err)
	}
	want := []CalculationEntry{entries[4], entries[3], entries[2], entries[0]}
	want[0].Expression = "#2+1"
	want[1].Expression = "#0+2"
	want[1].Error = ErrCalculationDependency.Error()
	want[1].Result = CalculationValue{}
	if !slices.Equal(sheet.History, want) {
		t.Fatalf("remapped history = %+v, want %+v", sheet.History, want)
	}
	reopened := testEngine(dir)
	if saved, err := reopened.History(); err != nil || !slices.Equal(saved, want) {
		t.Fatalf("reopened history = %+v, %v", saved, err)
	}
	if entry, err := reopened.Commit("#2+3"); err != nil || entry.Result.Value != "11" {
		t.Fatalf("reference after reopening: %+v, %v", entry, err)
	}
}

func TestCalculatorLinksRecoverFromInvalidUpstreamValue(t *testing.T) {
	e := testEngine(t.TempDir())
	source, err := e.Commit("2")
	if err != nil {
		t.Fatal(err)
	}
	for _, expression := range []string{"10 / #1", "#2 + 1", "3 * 3"} {
		if _, err := e.Commit(expression); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.Update(source.CreatedAt, "0"); err != nil {
		t.Fatal(err)
	}
	history, err := e.History()
	if err != nil || len(history) != 4 || history[0].Result.Value != "9" ||
		history[1].Error != ErrCalculationDependency.Error() || history[2].Error != ErrDivisionByZero.Error() {
		t.Fatalf("invalid dependent rows: %+v, %v", history, err)
	}
	if _, err := e.Update(source.CreatedAt, "5"); err != nil {
		t.Fatal(err)
	}
	history, err = e.History()
	if err != nil || len(history) != 4 || history[1].Error != "" || history[2].Error != "" ||
		history[1].Result.Value != "3" || history[2].Result.Value != "2" {
		t.Fatalf("recovered dependent rows: %+v, %v", history, err)
	}
}

func TestCalculatorFormatPersistsWithoutRoundingLinkedArithmetic(t *testing.T) {
	dir := t.TempDir()
	e := testEngine(dir)
	for _, expression := range []string{"1/3", "#1*3", "120.4"} {
		if _, err := e.Commit(expression); err != nil {
			t.Fatal(err)
		}
	}
	format := CalculatorFormat{Grouping: "thousands", DecimalPlaces: 0}
	if err := e.SaveFormat(format); err != nil {
		t.Fatal(err)
	}
	reopened := testEngine(dir)
	sheet, err := reopened.Sheet()
	if err != nil || sheet.Format != format || len(sheet.History) != 3 ||
		sheet.History[0].Result != (CalculationValue{Value: "120", Approximate: true}) ||
		sheet.History[1].Result.Value != "1" || sheet.History[2].Result.Value != "0" {
		t.Fatalf("rounded calculator sheet: %+v, %v", sheet, err)
	}
	if got, err := reopened.Preview("#1*3", nil); err != nil || got == nil || got.Value != "1" {
		t.Fatalf("linked preview lost its exact value: %+v, %v", got, err)
	}
	if val, grouping, ok, err := reopened.EvaluateLauncher("120 + .4"); err != nil || !ok || val.Value != "120" || grouping != "thousands" {
		t.Fatalf("launcher format: %+v %q %v %v", val, grouping, ok, err)
	}
	if err := reopened.SaveFormat(CalculatorFormat{Grouping: "none", DecimalPlaces: 8}); err != nil {
		t.Fatal(err)
	}
	sheet, err = reopened.Sheet()
	if err != nil || sheet.History[2].Result.Value != "0.33333333" {
		t.Fatalf("higher precision must recover digits from the expression: %+v, %v", sheet, err)
	}
	if err := reopened.SaveFormat(CalculatorFormat{Grouping: "invalid", DecimalPlaces: 8}); err == nil {
		t.Fatal("invalid grouping must fail")
	}
}

func TestPreviewEditingAnUnfinishedRowRecalculatesItsDependents(t *testing.T) {
	e := testEngine(t.TempDir())
	first, err := e.Commit("2+2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Commit("#1*3"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.DeleteResult(first.CreatedAt); err != nil {
		t.Fatal(err)
	}
	preview, err := e.PreviewEdit(first.CreatedAt, "2+3")
	if err != nil || len(preview) != 2 || preview[1].Pending || preview[1].Result.Value != "5" || preview[0].Result.Value != "15" {
		t.Fatalf("edited pending source and its dependent: %+v, %v", preview, err)
	}
	saved, err := e.History()
	if err != nil || !saved[1].Pending || saved[0].Error != ErrCalculationDependency.Error() {
		t.Fatalf("preview changed saved rows: %+v, %v", saved, err)
	}
}
