package agent

import (
	"compress/gzip"
	"encoding/json"
	"errors"

	"github.com/nachrivcost/cloudminati/internal/agentapi"
)

// fit sanitizes the report and, while it is over the size limits of the instance, halves its largest
// part: files and pods of any user must not stop the inventory. It returns how many items it dropped.
func fit(r *agentapi.Report, compressed, uncompressed int) (int, error) {
	dropped := sanitize(r)
	for {
		size, gz, err := encodedSize(r)
		if err != nil {
			return dropped, err
		}
		if size <= uncompressed && gz <= compressed {
			return dropped, nil
		}
		n := halveLargest(r)
		if n == 0 {
			return dropped, errors.New("the report is over the size limit")
		}
		dropped += n + sanitize(r) // scans of images whose workload is gone go too
	}
}

func encodedSize(r *agentapi.Report) (size, compressed int, err error) {
	var c counter
	zw := gzip.NewWriter(&c)
	body, err := json.Marshal(r)
	if err != nil {
		return 0, 0, err
	}
	if _, err := zw.Write(body); err != nil {
		return 0, 0, err
	}
	if err := zw.Close(); err != nil {
		return 0, 0, err
	}
	return len(body), int(c), nil
}

type counter int

func (c *counter) Write(p []byte) (int, error) {
	*c += counter(len(p))
	return len(p), nil
}

// halveLargest drops half of the list that takes the most bytes and returns how many items went. OS
// packages, which only root installs, go after everything else.
func halveLargest(r *agentapi.Report) int {
	var system, libraries []agentapi.Package
	for _, p := range r.Packages {
		if p.Kind == agentapi.KindLibrary {
			libraries = append(libraries, p)
		} else {
			system = append(system, p)
		}
	}
	largest, cut := 0, func() int { n := (len(system) + 1) / 2; system = system[:len(system)-n]; return n }
	consider := func(v any, n int, f func() int) {
		if n == 0 {
			return
		}
		if b, err := json.Marshal(v); err == nil && len(b) > largest {
			largest, cut = len(b), f
		}
	}
	consider(libraries, len(libraries), func() int { return half(&libraries) })
	consider(r.Containers, len(r.Containers), func() int { return halveContainers(r) })
	consider(r.Workloads, len(r.Workloads), func() int { return half(&r.Workloads) })
	consider(r.ImageScans, len(r.ImageScans), func() int { return half(&r.ImageScans) })
	consider(r.Certificates, len(r.Certificates), func() int { return half(&r.Certificates) })
	n := cut()
	r.Packages = append(system, libraries...)
	return n
}

func half[T any](xs *[]T) int {
	n := (len(*xs) + 1) / 2
	*xs = (*xs)[:len(*xs)-n]
	return n
}

// halveContainers cuts the packages of the container with the most, or the list when none has any.
func halveContainers(r *agentapi.Report) int {
	most := 0
	for i, c := range r.Containers {
		if len(c.Packages) > len(r.Containers[most].Packages) {
			most = i
		}
	}
	if len(r.Containers[most].Packages) == 0 {
		return half(&r.Containers)
	}
	return half(&r.Containers[most].Packages)
}
