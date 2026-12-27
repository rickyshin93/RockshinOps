package calculator

import (
	"encoding/json"
	"errors"
	"log"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/transfer"
	"rockshinops/internal/localjson"
)

var Opened = mygo.NewEvent[string]("calculatorOpened")
var HistoryChanged = mygo.NewEvent[bool]("calculatorHistoryChanged")

type CalculationEntry struct {
	Expression string           `json:"expression"`
	Result     CalculationValue `json:"result"`
	CreatedAt  time.Time        `json:"createdAt"`
	Error      string           `json:"error,omitempty"`
	Pending    bool             `json:"pending,omitempty"`
}

var (
	ErrCalculationNotFound       = errors.New("calculation_not_found")
	ErrCalculationHistoryChanged = errors.New("calculation_history_changed")
	ErrCalculationReferenceMerge = errors.New("calculation_reference_merge")
)

type CalculatorFormat struct {
	Grouping      string `json:"grouping"`
	DecimalPlaces int    `json:"decimalPlaces"`
}

const maxCalculatorDecimalPlaces = 10

func (f CalculatorFormat) Validate() error {
	switch f.Grouping {
	case "auto", "myriads", "thousands", "none":
	default:
		return errors.New("unsupported number grouping")
	}
	if f.DecimalPlaces < 0 || f.DecimalPlaces > maxCalculatorDecimalPlaces {
		return errors.New("decimal places must be between 0 and 10")
	}
	return nil
}

type CalculatorSheet struct {
	Format           CalculatorFormat   `json:"format"`
	History          []CalculationEntry `json:"history"`
	MaxDecimalPlaces int                `json:"maxDecimalPlaces"`
}

type CalculatorSaveResult struct {
	Entry CalculationEntry `json:"entry"`
	Sheet CalculatorSheet  `json:"sheet"`
}

// Engine owns calculator sheet persistence, cross-process write locking,
// display formatting, and main-thread keyboard-input-source management.
type Engine struct {
	dir           string
	defaultFormat CalculatorFormat
	mu            sync.Mutex
	input         calculatorInput
}

func NewEngine(configDir string, defaultFormat CalculatorFormat) *Engine {
	return &Engine{dir: configDir, defaultFormat: defaultFormat}
}

func (e *Engine) IPC() *Service { return &Service{engine: e} }

func (e *Engine) SetKeyboardSelector(fn func() (func() error, error)) {
	e.input.selectKeyboard = fn
}

func (e *Engine) SetWindowFocused(focused bool) error {
	e.input.focused = focused
	return e.input.sync()
}

func (e *Engine) ResetInput() error {
	e.input.page = false
	e.input.focused = false
	return e.input.sync()
}

// EvaluateLauncher evaluates a launcher query expression under the current
// calculator format without exposing Engine locking to the Launcher module.
func (e *Engine) EvaluateLauncher(expression string) (CalculationValue, string, bool, error) {
	expression = strings.TrimSpace(expression)
	exact, err := Parse(expression, true, nil)
	if err != nil {
		return CalculationValue{}, "", false, nil
	}
	e.mu.Lock()
	format, err := e.readFormat()
	e.mu.Unlock()
	if err != nil {
		return CalculationValue{}, "", true, err
	}
	return DisplayAt(exact, format.DecimalPlaces), format.Grouping, true, nil
}

func (e *Engine) CommitAndCopy(expression string) error {
	entry, err := e.Commit(expression)
	if err != nil {
		return err
	}
	NotifyHistoryChanged()
	return CopyRaw(entry.Result.Value)
}

func (e *Engine) formatPath() string {
	return filepath.Join(e.dir, "calculator-format.json")
}

func (e *Engine) historyPath() string {
	return filepath.Join(e.dir, "calculator.json")
}

func (e *Engine) readFormat() (CalculatorFormat, error) {
	data, err := os.ReadFile(e.formatPath())
	if errors.Is(err, os.ErrNotExist) {
		return e.defaultFormat, nil
	}
	if err != nil {
		return CalculatorFormat{}, err
	}
	var format CalculatorFormat
	if err := json.Unmarshal(data, &format); err != nil {
		return CalculatorFormat{}, err
	}
	return format, format.Validate()
}

func (e *Engine) SaveFormat(format CalculatorFormat) error {
	if err := format.Validate(); err != nil {
		return err
	}
	unlock, err := e.lockWrite()
	if err != nil {
		return err
	}
	defer unlock()
	return localjson.Write(e.formatPath(), format)
}

func (e *Engine) readInputs() (CalculatorFormat, []CalculationEntry, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	format, err := e.readFormat()
	if err != nil {
		return CalculatorFormat{}, nil, err
	}
	history, err := e.readHistory()
	return format, history, err
}

func (e *Engine) Sheet() (CalculatorSheet, error) {
	format, history, err := e.readInputs()
	if err != nil {
		return CalculatorSheet{}, err
	}
	return buildSheet(format, history), nil
}

func buildSheet(format CalculatorFormat, history []CalculationEntry) CalculatorSheet {
	if format.DecimalPlaces != calculationPlaces {
		for i, value := range calculationReferences(history) {
			if value != nil {
				history[len(history)-1-i].Result = DisplayAt(value, format.DecimalPlaces)
			}
		}
	}
	return CalculatorSheet{Format: format, History: history, MaxDecimalPlaces: maxCalculatorDecimalPlaces}
}

func (e *Engine) Preview(expression string, before *time.Time) (*CalculationValue, error) {
	result, err := e.resolve(expression, before)
	switch err {
	case ErrInvalidCalculation, ErrCalculationTooLong, ErrDivisionByZero, ErrCalculationTooLarge,
		ErrCalculationReference, ErrCalculationDependency, ErrCalculationNotFound:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &result, nil
}

func (e *Engine) PreviewEdit(createdAt time.Time, expression string, bindings ...map[string]string) ([]CalculationEntry, error) {
	format, history, err := e.readInputs()
	if err != nil {
		return nil, err
	}
	index := calculationIndex(history, createdAt)
	if index < 0 {
		return nil, ErrCalculationNotFound
	}
	if err := validateBindings(history, bindings); err != nil {
		return nil, err
	}
	history[index].Expression = strings.TrimSpace(expression)
	history[index].Pending = false
	preview := history[:index+1]
	recalculateRows(preview, calculationReferences(history[index+1:]), format.DecimalPlaces)
	return preview, nil
}

func (e *Engine) resolve(expression string, before *time.Time) (CalculationValue, error) {
	expression = strings.TrimSpace(expression)
	e.mu.Lock()
	defer e.mu.Unlock()
	format, err := e.readFormat()
	if err != nil {
		return CalculationValue{}, err
	}
	var prior []*big.Rat
	if strings.ContainsRune(expression, '#') {
		history, err := e.readHistory()
		if err != nil {
			return CalculationValue{}, err
		}
		if before != nil {
			index := calculationIndex(history, *before)
			if index < 0 {
				return CalculationValue{}, ErrCalculationNotFound
			}
			history = history[index+1:]
		}
		prior = calculationReferences(history)
	}
	exact, err := Parse(expression, false, prior)
	if err != nil {
		return CalculationValue{}, err
	}
	return DisplayAt(exact, format.DecimalPlaces), nil
}

func (e *Engine) lockWrite() (func(), error) {
	e.mu.Lock()
	if err := os.MkdirAll(e.dir, 0700); err != nil {
		e.mu.Unlock()
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(e.dir, "calculator.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		e.mu.Unlock()
		return nil, err
	}
	if err := localjson.LockFile(file); err != nil {
		_ = file.Close()
		e.mu.Unlock()
		return nil, err
	}
	return func() {
		// Closing the handle releases the operating-system lock, including on process exit.
		_ = file.Close()
		e.mu.Unlock()
	}, nil
}

func (e *Engine) readHistory() ([]CalculationEntry, error) {
	data, err := os.ReadFile(e.historyPath())
	if errors.Is(err, os.ErrNotExist) {
		return []CalculationEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	var history []CalculationEntry
	if err := json.Unmarshal(data, &history); err != nil {
		return nil, err
	}
	if history == nil {
		return nil, errors.New("calculator history must be an array")
	}
	seen := make(map[time.Time]bool, len(history))
	for _, entry := range history {
		id := entry.CreatedAt.UTC()
		if id.IsZero() || seen[id] {
			return nil, errors.New("calculator history contains a missing or duplicate row identity")
		}
		seen[id] = true
	}
	return history, nil
}

func (e *Engine) History() ([]CalculationEntry, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.readHistory()
}

func (e *Engine) Commit(expression string) (CalculationEntry, error) {
	saved, err := e.saveCalculation(expression, time.Time{}, nil, true)
	return saved.entry, err
}

func (e *Engine) Update(createdAt time.Time, expression string) (CalculationEntry, error) {
	if createdAt.IsZero() {
		return CalculationEntry{}, ErrCalculationNotFound
	}
	saved, err := e.saveCalculation(expression, createdAt, nil, false)
	return saved.entry, err
}

func (e *Engine) Save(expression string, row *time.Time, bindings ...map[string]string) (CalculatorSaveResult, error) {
	return e.save(expression, row, nil, bindings...)
}

func (e *Engine) SaveWithAnswer(expression string, row *time.Time, answer *mygo.Channel[CalculationValue], bindings ...map[string]string) (CalculatorSaveResult, error) {
	return e.save(expression, row, func(value CalculationValue) {
		if err := answer.Send(value); err != nil && !errors.Is(err, mygo.ErrChannelClosed) {
			log.Printf("send calculator answer: %v", err)
		}
	}, bindings...)
}

func (e *Engine) save(expression string, row *time.Time, showAnswer func(CalculationValue), bindings ...map[string]string) (CalculatorSaveResult, error) {
	var createdAt time.Time
	if row != nil {
		if row.IsZero() {
			return CalculatorSaveResult{}, ErrCalculationNotFound
		}
		createdAt = *row
	}
	saved, err := e.saveCalculation(expression, createdAt, showAnswer, false, bindings...)
	if err != nil {
		return CalculatorSaveResult{}, err
	}
	return CalculatorSaveResult{Entry: saved.entry, Sheet: buildSheet(saved.format, saved.history)}, nil
}

func (e *Engine) DeleteResult(createdAt time.Time) (CalculatorSheet, error) {
	return e.deleteResult(createdAt, false)
}

func (e *Engine) DeleteEquality(createdAt time.Time, displayed ...string) (CalculatorSheet, error) {
	return e.deleteResult(createdAt, true, displayed...)
}

func (e *Engine) deleteResult(createdAt time.Time, keepAnswer bool, displayed ...string) (CalculatorSheet, error) {
	unlock, err := e.lockWrite()
	if err != nil {
		return CalculatorSheet{}, err
	}
	defer unlock()
	format, err := e.readFormat()
	if err != nil {
		return CalculatorSheet{}, err
	}
	history, err := e.readHistory()
	if err != nil {
		return CalculatorSheet{}, err
	}
	index := calculationIndex(history, createdAt)
	if index < 0 {
		return CalculatorSheet{}, ErrCalculationNotFound
	}
	entry := &history[index]
	prior := calculationReferences(history[index+1:])
	if keepAnswer {
		if entry.Pending || entry.Error != "" {
			return CalculatorSheet{}, ErrCalculationDependency
		}
		exact, err := Parse(entry.Expression, false, prior)
		if err != nil {
			return CalculatorSheet{}, err
		}
		answer := DisplayAt(exact, format.DecimalPlaces).Value
		if len(displayed) > 0 && displayed[0] != answer {
			return CalculatorSheet{}, ErrCalculationHistoryChanged
		}
		if answer[0] >= '0' && answer[0] <= '9' {
			references := calculatorReferenceToken.FindAllStringIndex(entry.Expression, -1)
			if len(references) > 0 && references[len(references)-1][1] == len(entry.Expression) {
				return CalculatorSheet{}, ErrCalculationReferenceMerge
			}
		}
		entry.Expression += answer
	}
	entry.Pending = true
	entry.Result = CalculationValue{}
	entry.Error = ""
	recalculateRows(history[:index], append(prior, nil), calculationPlaces)
	if err := localjson.Write(e.historyPath(), history); err != nil {
		return CalculatorSheet{}, err
	}
	return buildSheet(format, history), nil
}

func (e *Engine) DeleteRow(createdAt time.Time) (CalculatorSheet, error) {
	unlock, err := e.lockWrite()
	if err != nil {
		return CalculatorSheet{}, err
	}
	defer unlock()
	format, err := e.readFormat()
	if err != nil {
		return CalculatorSheet{}, err
	}
	history, err := e.readHistory()
	if err != nil {
		return CalculatorSheet{}, err
	}
	index := calculationIndex(history, createdAt)
	if index < 0 {
		return CalculatorSheet{}, ErrCalculationNotFound
	}
	deletedRow := len(history) - index
	for i := range index {
		history[i].Expression = calculatorReferenceToken.ReplaceAllStringFunc(history[i].Expression, func(token string) string {
			row, err := strconv.Atoi(token[1:])
			if err != nil || row < deletedRow {
				return token
			}
			// A removed source keeps an unavailable reference without pointing at its successor.
			if row == deletedRow {
				return "#0"
			}
			return "#" + strconv.Itoa(row-1)
		})
	}
	history = slices.Delete(history, index, index+1)
	recalculateRows(history[:index], calculationReferences(history[index:]), calculationPlaces)
	if err := localjson.Write(e.historyPath(), history); err != nil {
		return CalculatorSheet{}, err
	}
	return buildSheet(format, history), nil
}

type calculatorSaved struct {
	entry   CalculationEntry
	format  CalculatorFormat
	history []CalculationEntry
}

func (e *Engine) saveCalculation(expression string, createdAt time.Time, showAnswer func(CalculationValue), reuseLast bool, bindings ...map[string]string) (calculatorSaved, error) {
	expression = strings.TrimSpace(expression)
	linked := strings.ContainsRune(expression, '#')
	var exact *big.Rat
	if showAnswer != nil && !linked {
		// Unlinked arithmetic can return an answer while another writer owns the store.
		format, err := e.readFormat()
		if err != nil {
			return calculatorSaved{}, err
		}
		exact, err = Parse(expression, false, nil)
		if err != nil {
			return calculatorSaved{}, err
		}
		showAnswer(DisplayAt(exact, format.DecimalPlaces))
	}
	unlock, err := e.lockWrite()
	if err != nil {
		return calculatorSaved{}, err
	}
	defer unlock()
	format, err := e.readFormat()
	if err != nil {
		return calculatorSaved{}, err
	}
	history, err := e.readHistory()
	if err != nil {
		return calculatorSaved{}, err
	}
	index := -1
	if !createdAt.IsZero() {
		index = calculationIndex(history, createdAt)
		if index < 0 {
			return calculatorSaved{}, ErrCalculationNotFound
		}
	}
	var prior []*big.Rat
	if linked {
		if err := validateBindings(history, bindings); err != nil {
			return calculatorSaved{}, err
		}
		prior = calculationReferences(history[index+1:])
	}
	if exact == nil {
		exact, err = Parse(expression, false, prior)
		if err != nil {
			return calculatorSaved{}, err
		}
		if showAnswer != nil {
			showAnswer(DisplayAt(exact, format.DecimalPlaces))
		}
	}
	result := DisplayAt(exact, format.DecimalPlaces)
	entry := CalculationEntry{Expression: expression, Result: Display(exact), CreatedAt: createdAt}
	if createdAt.IsZero() {
		if reuseLast && len(history) > 0 && history[0].Expression == expression && history[0].Result == entry.Result {
			entry := history[0]
			entry.Result = result
			return calculatorSaved{entry: entry, format: format, history: history}, nil
		}
		entry.CreatedAt = time.Now().UTC()
		for calculationIndex(history, entry.CreatedAt) >= 0 {
			entry.CreatedAt = entry.CreatedAt.Add(time.Nanosecond)
		}
		history = append([]CalculationEntry{entry}, history...)
	} else {
		history[index] = entry
		if index > 0 {
			if !linked {
				prior = calculationReferences(history[index+1:])
			}
			recalculateRows(history[:index], append(prior, exact), calculationPlaces)
		}
	}
	if err := localjson.Write(e.historyPath(), history); err != nil {
		return calculatorSaved{}, err
	}
	entry.Result = result
	return calculatorSaved{entry: entry, format: format, history: history}, nil
}

func recalculateRows(rows []CalculationEntry, prior []*big.Rat, decimals int) {
	for i := len(rows) - 1; i >= 0; i-- {
		if rows[i].Pending {
			prior = append(prior, nil)
			continue
		}
		exact, err := Parse(rows[i].Expression, false, prior)
		prior = append(prior, exact)
		if err != nil {
			rows[i].Error = err.Error()
			rows[i].Result = CalculationValue{}
		} else {
			rows[i].Error = ""
			rows[i].Result = DisplayAt(exact, decimals)
		}
	}
}

func calculationIndex(history []CalculationEntry, createdAt time.Time) int {
	return slices.IndexFunc(history, func(entry CalculationEntry) bool { return entry.CreatedAt.Equal(createdAt) })
}

// Ordinals in the editor refer to the rows it displayed. A different process
// may have deleted a row since then, even when all writes take the file lock.
func validateBindings(history []CalculationEntry, bindings []map[string]string) error {
	for _, binding := range bindings {
		for token, expected := range binding {
			number, err := strconv.Atoi(strings.TrimPrefix(token, "#"))
			actual := ""
			if err == nil && number > 0 && number <= len(history) {
				actual = history[len(history)-number].CreatedAt.Format(time.RFC3339Nano)
			}
			if actual != expected {
				return ErrCalculationHistoryChanged
			}
		}
	}
	return nil
}

// History is stored newest first and shown oldest first. References point to
// preceding rows, whose numbers are remapped on deletion.
func calculationReferences(history []CalculationEntry) []*big.Rat {
	prior := make([]*big.Rat, 0, len(history))
	for i := len(history) - 1; i >= 0; i-- {
		var exact *big.Rat
		if !history[i].Pending {
			exact, _ = Parse(history[i].Expression, false, prior)
		}
		prior = append(prior, exact)
	}
	return prior
}

func (e *Engine) ClearHistory() error {
	unlock, err := e.lockWrite()
	if err != nil {
		return err
	}
	defer unlock()
	return localjson.Write(e.historyPath(), []CalculationEntry{})
}

func NotifyHistoryChanged() {
	if err := HistoryChanged.Broadcast(true); err != nil {
		log.Printf("calculator history update: %v", err)
	}
}

func (e *Engine) Copy(value string) error {
	digits := strings.TrimPrefix(value, "-")
	if digits == "" || calculatorNumber.FindString(digits) != digits {
		return ErrInvalidCalculation
	}
	return CopyRaw(value)
}

func CopyRaw(value string) error {
	return mygo.Clipboard.Write(transfer.TextData(value))
}

// Service is the MyGo IPC adapter for the calculator domain.
type Service struct {
	engine *Engine
}

func (s *Service) SaveCalculatorFormat(format CalculatorFormat) error {
	return s.engine.SaveFormat(format)
}

func (s *Service) CalculatorSheet() (CalculatorSheet, error) {
	return s.engine.Sheet()
}

func (s *Service) CalculatorPreview(expression string, before *time.Time) (*CalculationValue, error) {
	return s.engine.Preview(expression, before)
}

func (s *Service) CalculatorPreviewEdit(createdAt time.Time, expression string, bindings ...map[string]string) ([]CalculationEntry, error) {
	return s.engine.PreviewEdit(createdAt, expression, bindings...)
}

func (s *Service) CalculatorHistory() ([]CalculationEntry, error) {
	return s.engine.History()
}

func (s *Service) CalculatorCommit(expression string) (CalculationEntry, error) {
	return s.engine.Commit(expression)
}

func (s *Service) CalculatorUpdate(createdAt time.Time, expression string) (CalculationEntry, error) {
	return s.engine.Update(createdAt, expression)
}

func (s *Service) CalculatorSave(expression string, row *time.Time, bindings ...map[string]string) (CalculatorSaveResult, error) {
	return s.engine.Save(expression, row, bindings...)
}

func (s *Service) CalculatorSaveWithAnswer(expression string, row *time.Time, answer *mygo.Channel[CalculationValue], bindings ...map[string]string) (CalculatorSaveResult, error) {
	return s.engine.SaveWithAnswer(expression, row, answer, bindings...)
}

func (s *Service) CalculatorDeleteResult(createdAt time.Time) (CalculatorSheet, error) {
	return s.engine.DeleteResult(createdAt)
}

func (s *Service) CalculatorDeleteEquality(createdAt time.Time, displayed ...string) (CalculatorSheet, error) {
	return s.engine.DeleteEquality(createdAt, displayed...)
}

func (s *Service) CalculatorDeleteRow(createdAt time.Time) (CalculatorSheet, error) {
	return s.engine.DeleteRow(createdAt)
}

func (s *Service) CalculatorClearHistory() error {
	return s.engine.ClearHistory()
}

func (s *Service) CalculatorCopy(value string) error {
	return s.engine.Copy(value)
}

func (s *Service) SetCalculatorInputActive(active bool) (err error) {
	mygo.RunOnMain(func() {
		s.engine.input.page = active
		err = s.engine.input.sync()
	})
	return err
}
