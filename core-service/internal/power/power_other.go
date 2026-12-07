//go:build !windows && !darwin && !linux

package power

func acquire(string) (*Hold, error) { return nil, ErrUnsupported }
