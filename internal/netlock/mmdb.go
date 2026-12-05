package netlock

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"os"
)

// GeoDB reads a MaxMind-format database (GeoLite2-City.mmdb or
// GeoLite2-Country.mmdb) so the country and city of an IP address can be
// found without any outside service. It is a small, read-only reader written
// for exactly this job and has no dependencies.
type GeoDB struct {
	buf        []byte
	data       []byte // the data section
	nodeCount  uint32
	recordBits int
	treeSize   uint32
	ipv4Start  uint32
	ipVersion  uint64
}

// Place is what we learn about an address.
type Place struct {
	Country string // ISO code, upper case, "" if unknown
	City    string // English name, "" if unknown
}

var metaMarker = []byte("\xAB\xCD\xEFMaxMind.com")

// OpenGeoDB loads a .mmdb file.
func OpenGeoDB(path string) (*GeoDB, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseGeoDB(b)
}

func parseGeoDB(b []byte) (*GeoDB, error) {
	i := bytes.LastIndex(b, metaMarker)
	if i < 0 {
		return nil, errors.New("not a MaxMind database (no metadata)")
	}
	d := &decoder{b: b[i+len(metaMarker):]}
	meta, _, err := d.decode(0)
	if err != nil {
		return nil, fmt.Errorf("bad metadata: %w", err)
	}
	m, ok := meta.(map[string]any)
	if !ok {
		return nil, errors.New("bad metadata")
	}
	nodes, _ := toUint(m["node_count"])
	bits, _ := toUint(m["record_size"])
	ipv, _ := toUint(m["ip_version"])
	if nodes == 0 || (bits != 24 && bits != 28 && bits != 32) {
		return nil, errors.New("unsupported database layout")
	}
	g := &GeoDB{buf: b, nodeCount: uint32(nodes), recordBits: int(bits), ipVersion: ipv}
	g.treeSize = g.nodeCount * uint32(g.recordBits) / 4
	if int(g.treeSize)+16 > i {
		return nil, errors.New("database is truncated")
	}
	g.data = b[g.treeSize+16 : i]
	if ipv == 6 {
		node := uint32(0)
		for k := 0; k < 96 && node < g.nodeCount; k++ {
			node = g.record(node, 0)
		}
		g.ipv4Start = node
	}
	return g, nil
}

func toUint(v any) (uint64, bool) {
	switch x := v.(type) {
	case uint64:
		return x, true
	}
	return 0, false
}

func (g *GeoDB) record(node uint32, bit int) uint32 {
	switch g.recordBits {
	case 24:
		o := node * 6
		if bit == 0 {
			return uint32(g.buf[o])<<16 | uint32(g.buf[o+1])<<8 | uint32(g.buf[o+2])
		}
		return uint32(g.buf[o+3])<<16 | uint32(g.buf[o+4])<<8 | uint32(g.buf[o+5])
	case 28:
		o := node * 7
		if bit == 0 {
			return (uint32(g.buf[o+3]&0xF0))<<20 | uint32(g.buf[o])<<16 | uint32(g.buf[o+1])<<8 | uint32(g.buf[o+2])
		}
		return (uint32(g.buf[o+3]&0x0F))<<24 | uint32(g.buf[o+4])<<16 | uint32(g.buf[o+5])<<8 | uint32(g.buf[o+6])
	default:
		o := node * 8
		if bit == 0 {
			return binary.BigEndian.Uint32(g.buf[o : o+4])
		}
		return binary.BigEndian.Uint32(g.buf[o+4 : o+8])
	}
}

// Lookup finds the country and city of an address. An address that is not in
// the database gives an empty Place and no error.
func (g *GeoDB) Lookup(addr netip.Addr) Place {
	addr = addr.Unmap()
	var bits []byte
	node := uint32(0)
	if addr.Is4() {
		a := addr.As4()
		bits = a[:]
		node = g.ipv4Start
	} else {
		if g.ipVersion != 6 {
			return Place{} // an IPv4-only database cannot answer for IPv6
		}
		a := addr.As16()
		bits = a[:]
	}
	for _, by := range bits {
		for k := 7; k >= 0; k-- {
			if node >= g.nodeCount {
				break
			}
			node = g.record(node, int(by>>uint(k))&1)
		}
	}
	if node <= g.nodeCount {
		return Place{}
	}
	off := int(node-g.nodeCount) - 16
	if off < 0 || off >= len(g.data) {
		return Place{}
	}
	d := &decoder{b: g.data}
	v, _, err := d.decode(off)
	if err != nil {
		return Place{}
	}
	rec, _ := v.(map[string]any)
	var p Place
	if c, ok := rec["country"].(map[string]any); ok {
		p.Country, _ = c["iso_code"].(string)
	}
	if p.Country == "" {
		if c, ok := rec["registered_country"].(map[string]any); ok {
			p.Country, _ = c["iso_code"].(string)
		}
	}
	if c, ok := rec["city"].(map[string]any); ok {
		if n, ok := c["names"].(map[string]any); ok {
			p.City, _ = n["en"].(string)
		}
	}
	return p
}

// decoder reads the MaxMind data format.
type decoder struct{ b []byte }

var errShort = errors.New("unexpected end of data")

// decode reads the value at off and returns it with the offset after it.
func (d *decoder) decode(off int) (any, int, error) {
	return d.decodeDepth(off, 0)
}

func (d *decoder) decodeDepth(off, depth int) (any, int, error) {
	if depth > 16 {
		return nil, 0, errors.New("data nested too deeply")
	}
	if off < 0 || off >= len(d.b) {
		return nil, 0, errShort
	}
	ctrl := d.b[off]
	off++
	typ := int(ctrl >> 5)
	if typ == 1 { // pointer
		size := int(ctrl>>3) & 3
		vvv := int(ctrl & 7)
		if off+size+1 > len(d.b) {
			return nil, 0, errShort
		}
		var ptr int
		switch size {
		case 0:
			ptr = vvv<<8 | int(d.b[off])
		case 1:
			ptr = (vvv<<16 | int(d.b[off])<<8 | int(d.b[off+1])) + 2048
		case 2:
			ptr = (vvv<<24 | int(d.b[off])<<16 | int(d.b[off+1])<<8 | int(d.b[off+2])) + 526336
		default:
			ptr = int(binary.BigEndian.Uint32(d.b[off : off+4]))
		}
		off += size + 1
		v, _, err := d.decodeDepth(ptr, depth+1)
		return v, off, err
	}
	if typ == 0 { // extended type
		if off >= len(d.b) {
			return nil, 0, errShort
		}
		typ = 7 + int(d.b[off])
		off++
	}
	size := int(ctrl & 0x1f)
	switch {
	case size == 29:
		if off+1 > len(d.b) {
			return nil, 0, errShort
		}
		size = 29 + int(d.b[off])
		off++
	case size == 30:
		if off+2 > len(d.b) {
			return nil, 0, errShort
		}
		size = 285 + (int(d.b[off])<<8 | int(d.b[off+1]))
		off += 2
	case size == 31:
		if off+3 > len(d.b) {
			return nil, 0, errShort
		}
		size = 65821 + (int(d.b[off])<<16 | int(d.b[off+1])<<8 | int(d.b[off+2]))
		off += 3
	}
	switch typ {
	case 7: // map
		m := make(map[string]any, size)
		for i := 0; i < size; i++ {
			k, next, err := d.decodeDepth(off, depth+1)
			if err != nil {
				return nil, 0, err
			}
			key, _ := k.(string)
			v, next2, err := d.decodeDepth(next, depth+1)
			if err != nil {
				return nil, 0, err
			}
			m[key] = v
			off = next2
		}
		return m, off, nil
	case 11: // array
		arr := make([]any, 0, size)
		for i := 0; i < size; i++ {
			v, next, err := d.decodeDepth(off, depth+1)
			if err != nil {
				return nil, 0, err
			}
			arr = append(arr, v)
			off = next
		}
		return arr, off, nil
	case 14: // boolean: the size is the value
		return size != 0, off, nil
	}
	if off+size > len(d.b) {
		return nil, 0, errShort
	}
	raw := d.b[off : off+size]
	off += size
	switch typ {
	case 2: // string
		return string(raw), off, nil
	case 3: // double
		if size != 8 {
			return nil, 0, errors.New("bad double")
		}
		return math.Float64frombits(binary.BigEndian.Uint64(raw)), off, nil
	case 15: // float
		if size != 4 {
			return nil, 0, errors.New("bad float")
		}
		return float64(math.Float32frombits(binary.BigEndian.Uint32(raw))), off, nil
	case 5, 6, 9, 10: // unsigned integers (uint128 is not needed here and is truncated)
		var n uint64
		for _, c := range raw {
			n = n<<8 | uint64(c)
		}
		return n, off, nil
	case 8: // int32
		var n uint32
		for _, c := range raw {
			n = n<<8 | uint32(c)
		}
		return int64(int32(n)), off, nil
	default: // bytes, cache container, end marker
		return raw, off, nil
	}
}
