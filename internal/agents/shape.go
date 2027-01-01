package agents

import "io"

// Limits on the JSON itself, checked while it is read: "{}," takes 3 bytes on the wire and some 80
// in memory, so a small report could exhaust it before Validate counts anything.
const (
	maxDepth       = 8
	maxTopElements = maxPackages + maxContainers + maxWorkloads + maxImagesPerReport + maxCertificates
	// maxNestedElements covers the packages of the image scans and the containers of the workloads.
	maxNestedElements = maxScanPackages + maxWorkloads*maxPodImages
)

// shape passes JSON through, counting the elements of its arrays and its depth. It does not
// validate the syntax: that is the decoder's job.
type shape struct {
	r                io.Reader
	stack            [maxDepth]byte
	depth            int
	inString, escape bool
	top, nested      int
	err              error
}

func (s *shape) Read(p []byte) (int, error) {
	if s.err != nil {
		return 0, s.err
	}
	n, err := s.r.Read(p)
	for _, c := range p[:n] {
		if s.err = s.next(c); s.err != nil {
			return 0, s.err
		}
	}
	return n, err
}

func (s *shape) next(c byte) error {
	switch {
	case s.escape:
		s.escape = false
	case s.inString:
		s.escape, s.inString = c == '\\', c != '"'
	case c == '"':
		s.inString = true
	case c == '{' || c == '[':
		if s.depth == maxDepth {
			return invalid("nested too deep")
		}
		s.stack[s.depth] = c
		s.depth++
		if c == '[' {
			return s.element()
		}
	case (c == '}' || c == ']') && s.depth > 0:
		s.depth--
	case c == ',' && s.depth > 0 && s.stack[s.depth-1] == '[':
		return s.element()
	}
	return nil
}

// element counts one element of the innermost array.
func (s *shape) element() error {
	if s.depth <= 2 {
		s.top++
	} else {
		s.nested++
	}
	if s.top > maxTopElements || s.nested > maxNestedElements {
		return invalid("too many items")
	}
	return nil
}
