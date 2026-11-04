package workflow

import (
	"context"
	"fmt"
	"strings"

	"github.com/juansanjose/virtual-datacenter/internal/devices"
)

// ribContains asks the device for its received BGP table and looks for the prefix.
//
// It is implemented here rather than on the Device interface because the
// interface should stay small, and because the parsing rule is a property of the
// output format rather than of the device. FRR's table rows are indented
// (" *>  10.10.0.0/24 ..."), so the match is a prefix scan of the whole table, not
// a regexp anchored at the start of a line.
func ribContains(ctx context.Context, dev devices.Device, prefix string) (bool, error) {
	type ribber interface {
		RIB(ctx context.Context) ([]string, error)
	}
	if r, ok := dev.(ribber); ok {
		entries, err := r.RIB(ctx)
		if err != nil {
			return false, err
		}
		for _, e := range entries {
			if strings.Contains(e, prefix) {
				return true, nil
			}
		}
		return false, nil
	}
	return false, fmt.Errorf("device %s cannot report a RIB (does not implement RIB)", dev.Name())
}
