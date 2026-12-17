package server

import "container/list"

// Each registry owns one bounded cache of immutable, fully filtered responses.
// Registry.mu protects the index and in-flight builds, never socket writes.
const (
	maxTopologyBytes = 32 << 20
	maxTopologyViews = 1024
)

type viewKey struct {
	namespace, viewer string
	degraded          bool
}

type viewBuild struct {
	viewKey
	base string
}

type cachedView struct {
	key           viewKey
	base, version string
	body, probe   []byte
}

type topologyCache struct {
	views    map[viewKey]*list.Element
	lru      list.List
	bytes    int
	building map[viewBuild]chan struct{}
}

func (c *topologyCache) get(key viewKey, base string) *cachedView {
	if e := c.views[key]; e != nil {
		v := e.Value.(*cachedView)
		if v.base == base {
			c.lru.MoveToFront(e)
			return v
		}
		c.remove(e)
	}
	return nil
}

func (c *topologyCache) remove(e *list.Element) {
	v := c.lru.Remove(e).(*cachedView)
	c.bytes -= cap(v.body) + cap(v.probe)
	delete(c.views, v.key)
}

func (c *topologyCache) put(v *cachedView) {
	key, size := v.key, cap(v.body)+cap(v.probe)
	if e := c.views[key]; e != nil {
		c.remove(e)
	}
	if size > maxTopologyBytes {
		return
	}
	if c.views == nil {
		c.views = make(map[viewKey]*list.Element)
	}
	for len(c.views) >= maxTopologyViews || c.bytes+size > maxTopologyBytes {
		c.remove(c.lru.Back())
	}
	c.views[key] = c.lru.PushFront(v)
	c.bytes += size
}

// Followers retry admission and authorization after the builder completes.
// In particular, a cold build may discover viewer-specific parent hints.
func (c *topologyCache) begin(k viewBuild) (<-chan struct{}, bool) {
	if ch := c.building[k]; ch != nil {
		return ch, false
	}
	if c.building == nil {
		c.building = make(map[viewBuild]chan struct{})
	}
	ch := make(chan struct{})
	c.building[k] = ch
	return ch, true
}

func (c *topologyCache) finish(k viewBuild) {
	close(c.building[k])
	delete(c.building, k)
}

// Keep in-flight waiters attached to their leaders across a replica rebuild.
func (c *topologyCache) clearViews() {
	c.views = nil
	c.bytes = 0
	c.lru.Init()
}
