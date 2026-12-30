package record

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/XiaoBinGan/golang-anything/internal/harness"
)

// dropAccounting is what one completed recorder attempt left out. Measured is
// false for recorders that neither report progress nor write a drop listing:
// the host cannot count what their driver never exposed.
type dropAccounting struct {
	measured     bool
	generated    int
	dropped      []harness.DroppedCase
	inapplicable int
}

// generatedInputs is the number of inputs a retrying recorder was given. The
// progress file names every queue position it started (including positions the
// driver itself skips), and a retry rewrites it from the last omission onward.
// The omitted positions therefore cover the tail when the last attempt runs no
// calls at all. This is the Go form of the generated list upstream passes to
// record_with.
func generatedInputs(work string, omitted []int) int {
	generated := 0
	for _, index := range omitted {
		if index+1 > generated {
			generated = index + 1
		}
	}
	raw, err := os.ReadFile(filepath.Join(work, "record-progress"))
	if err != nil {
		return generated
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		index, err := strconv.Atoi(fields[0])
		if err != nil || index < 0 {
			continue
		}
		if index+1 > generated {
			generated = index + 1
		}
	}
	return generated
}

// timedOutCount reads the entries writeTimedOut saved for this run.
func timedOutCount(work string) int {
	raw, err := os.ReadFile(filepath.Join(work, harness.TimedOutFile))
	if err != nil {
		return 0
	}
	var entries []any
	if json.Unmarshal(raw, &entries) != nil {
		return 0
	}
	return len(entries)
}

// accountStaged counts what a recorder left out before its output replaces the
// crate's cases.jsonl. A missing count (measured false) is used when the driver
// supplied neither progress positions nor a dropped listing. When the loss is
// over the allowance it returns upstream's refusal and installs nothing.
func accountStaged(crateDir, staged, work string, generated int, measured bool, allowed int) (*dropAccounting, error) {
	accounted := &dropAccounting{generated: generated, measured: measured}
	if !measured {
		if _, _, ok := harness.ReadDropped(work); !ok {
			return accounted, nil
		}
	}
	generated, all := harness.Drops(crateDir, staged, generated)
	accounted.generated = generated
	accounted.measured = true
	for _, item := range all {
		if item.Kind == harness.Inapplicable {
			accounted.inapplicable++
			continue
		}
		accounted.dropped = append(accounted.dropped, item)
	}
	// The timeout list is separate from the drivers' own drop listings. Each
	// stopped input is still an input this recording lost, so the allowance has
	// to cover it as well. harness.Drops already excluded these from its
	// missing-line fallback, so adding them here cannot count one twice.
	if timedOut := timedOutCount(work); timedOut > 0 {
		kind := "not recorded: the original ran too long on this input"
		for i := 0; i < timedOut; i++ {
			accounted.dropped = append(accounted.dropped, harness.DroppedCase{Kind: kind, Function: "?", Input: ""})
		}
	}
	if accounted.inapplicable > 0 {
		fmt.Fprintf(os.Stderr, "%d of %d generated inputs do not fit the original's parameter types, so it cannot be called with them: they are not in the recording\n", accounted.inapplicable, generated)
	}
	if len(accounted.dropped) > harness.AllowDropped(allowed) {
		_, statErr := os.Stat(filepath.Join(crateDir, "cases.jsonl"))
		return nil, fmt.Errorf("%s", harness.DroppedRefusal(generated, accounted.dropped, crateDir, statErr == nil, ""))
	}
	return accounted, nil
}

// applyDropAccounting copies a measured accounting onto the summary and the
// persisted recorded-from counts. Upstream records generated and dropped there
// so gate can later require --accept-dropped.
func applyDropAccounting(crateDir string, sum *Summary, accounted *dropAccounting) error {
	if accounted == nil || !accounted.measured {
		return nil
	}
	sum.Generated = accounted.generated
	sum.Dropped = len(accounted.dropped)
	sum.DroppedCases = accounted.dropped
	sum.Inapplicable = accounted.inapplicable
	path := filepath.Join(crateDir, "recorded-from.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	meta := map[string]any{}
	if err := json.Unmarshal(raw, &meta); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	meta["generated"] = accounted.generated
	meta["dropped"] = len(accounted.dropped)
	if accounted.inapplicable > 0 {
		meta["inapplicable"] = accounted.inapplicable
	}
	body, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(body, '\n'), 0o644)
}
