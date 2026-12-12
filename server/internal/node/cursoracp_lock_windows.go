//go:build windows

package node

type cursorACPSessionLock struct{}

func acquireCursorACPSessionLock(_ string) (*cursorACPSessionLock, error) {
	return &cursorACPSessionLock{}, nil
}

func (l *cursorACPSessionLock) Release() {}

func defaultCursorACPExternalOpen(_ string, _ int) (int, bool) {
	return 0, false
}
