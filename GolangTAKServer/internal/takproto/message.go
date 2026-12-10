package takproto

import (
	"errors"
	"strconv"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

const eventBufferBytes = 256

const Magic = 0xbf

const Version = 1

var ErrNoEvent = errors.New("takproto: message has no event")

type Control struct {
	MinVersion uint32
	MaxVersion uint32
	ContactUID string
}

type Message struct {
	Event          *cot.Event
	Control        *Control
	SubmissionTime uint64
	CreationTime   uint64
}

func millis(t time.Time) uint64 {
	if t.IsZero() || t.UnixMilli() < 0 {
		return 0
	}
	return uint64(t.UnixMilli())
}

func Marshal(e *cot.Event) []byte {
	ev := marshalEvent(e)
	b := make([]byte, 0, len(ev)+8)
	return appendBytes(b, takMessageEvent, ev)
}

func MarshalControl(c Control) []byte {
	var cb []byte
	cb = appendUint(cb, takControlMinVersion, uint64(c.MinVersion))
	cb = appendUint(cb, takControlMaxVersion, uint64(c.MaxVersion))
	cb = appendString(cb, takControlContactUID, c.ContactUID)
	return appendBytes(nil, takMessageControl, cb)
}

func marshalEvent(e *cot.Event) []byte {
	b := make([]byte, 0, eventBufferBytes)
	b = appendString(b, cotEventType, e.Type)
	b = appendString(b, cotEventAccess, e.Access)
	b = appendString(b, cotEventQoS, e.QoS)
	b = appendString(b, cotEventOpex, e.Opex)
	b = appendString(b, cotEventUID, e.UID)
	b = appendUint(b, cotEventSendTime, millis(e.Time))
	b = appendUint(b, cotEventStart, millis(e.Start))
	b = appendUint(b, cotEventStale, millis(e.Stale))
	b = appendString(b, cotEventHow, e.How)
	b = appendDouble(b, cotEventLat, e.Point.Lat)
	b = appendDouble(b, cotEventLon, e.Point.Lon)
	b = appendDouble(b, cotEventHae, e.Point.Hae)
	b = appendDouble(b, cotEventCe, e.Point.Ce)
	b = appendDouble(b, cotEventLe, e.Point.Le)
	b = appendBytes(b, cotEventDetail, marshalDetail(e.Detail))
	b = appendString(b, cotEventCaveat, e.Caveat)
	b = appendString(b, cotEventReleasable, e.Releasable)
	return b
}

func onlyAttrs(n *xmltree.Node, required []string, optional ...string) bool {
	if len(n.Children) > 0 || n.Text != "" {
		return false
	}
	for _, r := range required {
		if !n.HasAttr(r) {
			return false
		}
	}
	for _, a := range n.Attrs {
		ok := false
		for _, r := range required {
			if a.Name == r {
				ok = true
				break
			}
		}
		for _, o := range optional {
			if a.Name == o {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	seen := map[string]bool{}
	for _, a := range n.Attrs {
		if seen[a.Name] {
			return false
		}
		seen[a.Name] = true
	}
	return true
}

func marshalDetail(d *xmltree.Node) []byte {
	if d == nil {
		return nil
	}
	counts := map[string]int{}
	for _, c := range d.Children {
		counts[c.Name]++
	}
	var contact, group, ploc, status, takv, track []byte
	var rest []byte
	if d.Text != "" {
		rest = xmltree.EscapeText(rest, d.Text)
	}
	for _, c := range d.Children {
		if counts[c.Name] == 1 {
			switch c.Name {
			case "contact":
				if onlyAttrs(c, []string{"callsign"}, "endpoint") {
					contact = appendString(contact, contactEndpoint, c.Attr("endpoint"))
					contact = appendString(contact, contactCallsign, c.Attr("callsign"))
					continue
				}
			case "__group":
				if onlyAttrs(c, []string{"name", "role"}) {
					group = appendString(group, groupName, c.Attr("name"))
					group = appendString(group, groupRole, c.Attr("role"))
					continue
				}
			case "precisionlocation":
				if onlyAttrs(c, []string{"geopointsrc", "altsrc"}) {
					ploc = appendString(ploc, precisionLocationGeopointSource, c.Attr("geopointsrc"))
					ploc = appendString(ploc, precisionLocationAltitudeSource, c.Attr("altsrc"))
					continue
				}
			case "status":
				if onlyAttrs(c, []string{"battery"}) {
					if v, err := strconv.ParseUint(c.Attr("battery"), 10, 32); err == nil {
						status = appendUint(status, statusBattery, v)
						continue
					}
				}
			case "takv":
				if onlyAttrs(c, []string{"device", "platform", "os", "version"}) {
					takv = appendString(takv, takvDevice, c.Attr("device"))
					takv = appendString(takv, takvPlatform, c.Attr("platform"))
					takv = appendString(takv, takvOS, c.Attr("os"))
					takv = appendString(takv, takvVersion, c.Attr("version"))
					continue
				}
			case "track":
				if onlyAttrs(c, []string{"speed", "course"}) {
					sp, err1 := strconv.ParseFloat(c.Attr("speed"), 64)
					co, err2 := strconv.ParseFloat(c.Attr("course"), 64)
					if err1 == nil && err2 == nil && cot.Finite(sp, 0) == sp && cot.Finite(co, 0) == co {
						track = appendDouble(track, trackSpeed, sp)
						track = appendDouble(track, trackCourse, co)
						continue
					}
				}
			}
		}
		rest = c.AppendXML(rest)
	}
	var b []byte
	if len(rest) > 0 {
		b = appendBytes(b, detailXML, rest)
	}
	if contact != nil {
		b = appendBytes(b, detailContact, contact)
	}
	if group != nil {
		b = appendBytes(b, detailGroup, group)
	}
	if ploc != nil {
		b = appendBytes(b, detailPrecisionLocation, ploc)
	}
	if status != nil {
		b = appendBytes(b, detailStatus, status)
	}
	if takv != nil {
		b = appendBytes(b, detailTakv, takv)
	}
	if track != nil {
		b = appendBytes(b, detailTrack, track)
	}
	return b
}

func Unmarshal(b []byte) (*Message, error) {
	m := &Message{}
	err := eachField(b, func(f field) error {
		switch f.num {
		case takMessageControl:
			if f.wire != wireBytes {
				return ErrWireType
			}
			c, err := unmarshalControl(f.bytes)
			if err != nil {
				return err
			}
			m.Control = c
		case takMessageEvent:
			if f.wire != wireBytes {
				return ErrWireType
			}
			e, err := unmarshalEvent(f.bytes)
			if err != nil {
				return err
			}
			m.Event = e
		case takMessageSubmissionTime:
			m.SubmissionTime = f.uint()
		case takMessageCreationTime:
			m.CreationTime = f.uint()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return m, nil
}

func UnmarshalEvent(b []byte) (*cot.Event, error) {
	m, err := Unmarshal(b)
	if err != nil {
		return nil, err
	}
	if m.Event == nil {
		return nil, ErrNoEvent
	}
	return m.Event, nil
}

func unmarshalControl(b []byte) (*Control, error) {
	c := &Control{}
	err := eachField(b, func(f field) error {
		switch f.num {
		case takControlMinVersion:
			c.MinVersion = uint32(f.uint())
		case takControlMaxVersion:
			c.MaxVersion = uint32(f.uint())
		case takControlContactUID:
			c.ContactUID = f.str()
		}
		return nil
	})
	return c, err
}

func fromMillis(v uint64) time.Time {
	if v == 0 || v > 1<<62 {
		return time.Time{}
	}
	return time.UnixMilli(int64(v)).UTC()
}

func unmarshalEvent(b []byte) (*cot.Event, error) {
	e := &cot.Event{Version: "2.0", Point: cot.Point{}}
	var detail []byte
	hasDetail := false
	err := eachField(b, func(f field) error {
		switch f.num {
		case cotEventType:
			e.Type = f.str()
		case cotEventAccess:
			e.Access = f.str()
		case cotEventQoS:
			e.QoS = f.str()
		case cotEventOpex:
			e.Opex = f.str()
		case cotEventUID:
			e.UID = f.str()
		case cotEventSendTime:
			e.Time = fromMillis(f.uint())
		case cotEventStart:
			e.Start = fromMillis(f.uint())
		case cotEventStale:
			e.Stale = fromMillis(f.uint())
		case cotEventHow:
			e.How = f.str()
		case cotEventLat:
			e.Point.Lat = cot.Finite(f.double(), 0)
		case cotEventLon:
			e.Point.Lon = cot.Finite(f.double(), 0)
		case cotEventHae:
			e.Point.Hae = cot.Finite(f.double(), cot.Unknown)
		case cotEventCe:
			e.Point.Ce = cot.Finite(f.double(), cot.Unknown)
		case cotEventLe:
			e.Point.Le = cot.Finite(f.double(), cot.Unknown)
		case cotEventDetail:
			if f.wire != wireBytes {
				return ErrWireType
			}
			detail = f.bytes
			hasDetail = true
		case cotEventCaveat:
			e.Caveat = f.str()
		case cotEventReleasable:
			e.Releasable = f.str()
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if e.UID == "" {
		return nil, cot.ErrNoUID
	}
	if e.Type == "" {
		return nil, cot.ErrNoType
	}
	e.Detail = xmltree.New("detail")
	if hasDetail {
		if err := unmarshalDetail(detail, e.Detail); err != nil {
			return nil, err
		}
	}
	e.Normalize()
	return e, nil
}

func unmarshalDetail(b []byte, d *xmltree.Node) error {
	var xmlDetail []byte
	typed := map[string]*xmltree.Node{}
	err := eachField(b, func(f field) error {
		if f.num >= 1 && f.num <= 7 && f.wire != wireBytes {
			return ErrWireType
		}
		switch f.num {
		case detailXML:
			xmlDetail = f.bytes
		case detailContact:
			n := xmltree.New("contact")
			var endpoint, callsign string
			if err := eachField(f.bytes, func(g field) error {
				switch g.num {
				case contactEndpoint:
					endpoint = g.str()
				case contactCallsign:
					callsign = g.str()
				}
				return nil
			}); err != nil {
				return err
			}
			n.SetAttr("callsign", callsign)
			if endpoint != "" {
				n.SetAttr("endpoint", endpoint)
			}
			typed["contact"] = n
		case detailGroup:
			var name, role string
			if err := eachField(f.bytes, func(g field) error {
				switch g.num {
				case groupName:
					name = g.str()
				case groupRole:
					role = g.str()
				}
				return nil
			}); err != nil {
				return err
			}
			typed["__group"] = xmltree.New("__group", "name", name, "role", role)
		case detailPrecisionLocation:
			var gp, alt string
			if err := eachField(f.bytes, func(g field) error {
				switch g.num {
				case precisionLocationGeopointSource:
					gp = g.str()
				case precisionLocationAltitudeSource:
					alt = g.str()
				}
				return nil
			}); err != nil {
				return err
			}
			typed["precisionlocation"] = xmltree.New("precisionlocation", "geopointsrc", gp, "altsrc", alt)
		case detailStatus:
			var battery uint64
			if err := eachField(f.bytes, func(g field) error {
				if g.num == statusBattery {
					battery = g.uint()
				}
				return nil
			}); err != nil {
				return err
			}
			typed["status"] = xmltree.New("status", "battery", strconv.FormatUint(uint64(uint32(battery)), 10))
		case detailTakv:
			var dev, plat, os, ver string
			if err := eachField(f.bytes, func(g field) error {
				switch g.num {
				case takvDevice:
					dev = g.str()
				case takvPlatform:
					plat = g.str()
				case takvOS:
					os = g.str()
				case takvVersion:
					ver = g.str()
				}
				return nil
			}); err != nil {
				return err
			}
			typed["takv"] = xmltree.New("takv", "device", dev, "platform", plat, "os", os, "version", ver)
		case detailTrack:
			var speed, course float64
			if err := eachField(f.bytes, func(g field) error {
				switch g.num {
				case trackSpeed:
					speed = cot.Finite(g.double(), 0)
				case trackCourse:
					course = cot.Finite(g.double(), 0)
				}
				return nil
			}); err != nil {
				return err
			}
			typed["track"] = xmltree.New("track", "speed", cot.FormatFloat(speed), "course", cot.FormatFloat(course))
		}
		return nil
	})
	if err != nil {
		return err
	}
	var extra []*xmltree.Node
	var text string
	if len(xmlDetail) > 0 {
		wrapped := make([]byte, 0, len(xmlDetail)+len("<detail></detail>"))
		wrapped = append(wrapped, "<detail>"...)
		wrapped = append(wrapped, xmlDetail...)
		wrapped = append(wrapped, "</detail>"...)
		if n, err := xmltree.Parse(wrapped); err == nil {
			extra = n.Children
			text = n.Text
		}
	}
	for _, name := range []string{"contact", "__group", "precisionlocation", "status", "takv", "track"} {
		n, ok := typed[name]
		if !ok {
			continue
		}
		overridden := false
		for _, x := range extra {
			if x.Name == name {
				overridden = true
				break
			}
		}
		if !overridden {
			d.Add(n)
		}
	}
	d.Children = append(d.Children, extra...)
	d.Text = text
	return nil
}
