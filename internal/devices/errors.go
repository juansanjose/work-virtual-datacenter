package devices

import "errors"

// ErrRejected means the device refused a command.
//
// It is a sentinel because the refusal is deterministic: sending the same commands again will be
// refused again, so a retry loop only delays the failure and multiplies the evidence. Callers wrap it
// with the device's own words, and `errors.Is` is how they tell it apart from a transport problem
// (a timeout, a dead container) which is worth retrying.
var ErrRejected = errors.New("the device rejected a command")
