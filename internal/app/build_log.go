package app

const (
	buildLogHeadSize = 64 << 10
	buildLogTailSize = (1 << 20) - buildLogHeadSize
)

// buildLog keeps the initial build plan and the most recent output, which
// normally includes the final error or the successfully built store path.
type buildLog struct {
	head      []byte
	tail      []byte
	tailStart int
	truncated bool
}

func (l *buildLog) Write(p []byte) (int, error) {
	size := len(p)
	headBytes := min(len(p), buildLogHeadSize-len(l.head))
	l.head = append(l.head, p[:headBytes]...)
	p = p[headBytes:]

	tailBytes := min(len(p), buildLogTailSize-len(l.tail))
	l.tail = append(l.tail, p[:tailBytes]...)
	p = p[tailBytes:]
	if len(p) == 0 {
		return size, nil
	}

	l.truncated = true
	if len(p) >= buildLogTailSize {
		copy(l.tail, p[len(p)-buildLogTailSize:])
		l.tailStart = 0
		return size, nil
	}
	// The tail is full. Overwrite the oldest bytes, wrapping at the end.
	written := copy(l.tail[l.tailStart:], p)
	copy(l.tail, p[written:])
	l.tailStart = (l.tailStart + len(p)) % buildLogTailSize
	return size, nil
}

func (l *buildLog) String() string {
	if !l.truncated {
		return string(l.head) + string(l.tail)
	}
	return string(l.head) + "\n\n[NixHostForge: middle of build log omitted]\n\n" +
		string(l.tail[l.tailStart:]) + string(l.tail[:l.tailStart])
}
