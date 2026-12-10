package takproto

import (
	"encoding/base64"
	"strconv"
	"strings"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/cot"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/xmltree"
)

const (
	CRUDCreate = 1
	CRUDRead   = 2
	CRUDUpdate = 3
	CRUDDelete = 4
)

type ContactEntry struct {
	Operation     int
	UID           string
	Callsign      string
	Phone         string
	Sip           string
	DirectConnect string
}

type Provenance struct {
	ServerID   string
	ServerName string
}

type FedEvent struct {
	Event        *cot.Event
	Contact      *ContactEntry
	Groups       []string
	Provenance   []Provenance
	MaxHops      int64
	CurrentHops  int64
	HopLimits    []byte
	FeedUID      string
	MissionGUIDs []string
}

func appendInt(b []byte, field int, v int64) []byte {
	if v == 0 {
		return b
	}
	b = appendTag(b, field, wireVarint)
	return AppendVarint(b, uint64(v))
}

func appendRepeated(b []byte, field int, vals []string) []byte {
	for _, v := range vals {
		b = appendTag(b, field, wireBytes)
		b = AppendVarint(b, uint64(len(v)))
		b = append(b, v...)
	}
	return b
}

func MarshalGeoEvent(e *cot.Event) []byte {
	return marshalGeo(e, "", nil)
}

func marshalGeo(e *cot.Event, feedUID string, missionGUIDs []string) []byte {
	var b []byte
	b = appendInt(b, geoSendTime, int64(millis(e.Time)))
	b = appendInt(b, geoStart, int64(millis(e.Start)))
	b = appendInt(b, geoStale, int64(millis(e.Stale)))
	b = appendDouble(b, geoLat, e.Point.Lat)
	b = appendDouble(b, geoLon, e.Point.Lon)
	b = appendDouble(b, geoHae, e.Point.Hae)
	b = appendDouble(b, geoCe, e.Point.Ce)
	b = appendDouble(b, geoLe, e.Point.Le)
	b = appendString(b, geoUID, e.UID)
	b = appendString(b, geoType, e.Type)
	b = appendString(b, geoHow, e.How)
	d := e.Detail.Clone()
	if d == nil {
		d = xmltree.New("detail")
	}
	d.Name = "detail"
	var speed, course float64
	var battery int64
	var ploc, palt string
	if tr := d.Child("track"); tr != nil && tr.HasAttr("speed") && tr.HasAttr("course") {
		d.Remove(tr)
		speed, _ = strconv.ParseFloat(tr.Attr("speed"), 64)
		course, _ = strconv.ParseFloat(tr.Attr("course"), 64)
	}
	if st := d.Child("status"); st != nil && st.HasAttr("battery") && !st.HasAttr("readiness") {
		d.Remove(st)
		v, _ := strconv.ParseFloat(st.Attr("battery"), 64)
		battery = int64(v)
	}
	if pl := d.Child("precisionlocation"); pl != nil && pl.HasAttr("geopointsrc") && pl.HasAttr("altsrc") {
		d.Remove(pl)
		ploc, palt = pl.Attr("geopointsrc"), pl.Attr("altsrc")
	}
	var image []byte
	if im := d.Child("image"); im != nil {
		if raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(im.Text)); err == nil && len(raw) > 0 {
			image = raw
			im.Text = ""
		}
	}
	var ptpUIDs, ptpCallsigns, missions []string
	for _, dest := range e.Dests() {
		if dest.UID != "" {
			ptpUIDs = append(ptpUIDs, dest.UID)
		}
		if dest.Callsign != "" {
			ptpCallsigns = append(ptpCallsigns, dest.Callsign)
		}
		if dest.Mission != "" {
			missions = append(missions, dest.Mission)
		}
	}
	b = appendString(b, geoOtherDetail, d.String())
	b = appendInt(b, geoBattery, battery)
	b = appendString(b, geoPrecisionGeopoint, ploc)
	b = appendString(b, geoPrecisionAltitude, palt)
	b = appendDouble(b, geoSpeed, cot.Finite(speed, 0))
	b = appendDouble(b, geoCourse, cot.Finite(course, 0))
	if image != nil {
		b = appendBytes(b, geoImage, MarshalBlob(Blob{Type: BlobImage, Data: image}))
	}
	b = appendRepeated(b, geoPtpUIDs, ptpUIDs)
	b = appendRepeated(b, geoPtpCallsigns, ptpCallsigns)
	b = appendString(b, geoFeedUID, feedUID)
	b = appendRepeated(b, geoMissions, missions)
	b = appendString(b, geoAccess, e.Access)
	b = appendString(b, geoCaveat, e.Caveat)
	b = appendString(b, geoReleasable, e.Releasable)
	b = appendRepeated(b, geoMissionGUIDs, missionGUIDs)
	return b
}

func MarshalFed(f FedEvent) []byte {
	var b []byte
	if f.Event != nil {
		b = appendBytes(b, fedEventEvent, marshalGeo(f.Event, f.FeedUID, f.MissionGUIDs))
	}
	if c := f.Contact; c != nil {
		var cb []byte
		cb = appendInt(cb, fedContactOperation, int64(c.Operation))
		cb = appendString(cb, fedContactUID, c.UID)
		cb = appendString(cb, fedContactCallsign, c.Callsign)
		cb = appendString(cb, fedContactPhone, c.Phone)
		cb = appendString(cb, fedContactSip, c.Sip)
		cb = appendString(cb, fedContactDirectConnect, c.DirectConnect)
		b = appendBytes(b, fedEventContact, cb)
	}
	b = appendRepeated(b, fedEventGroup, f.Groups)
	for _, p := range f.Provenance {
		var pb []byte
		pb = appendString(pb, provenanceServerID, p.ServerID)
		pb = appendString(pb, provenanceServerName, p.ServerName)
		b = appendBytes(b, fedEventProvenance, pb)
	}
	if f.MaxHops > 0 || f.CurrentHops > 0 {
		var hb []byte
		hb = appendInt(hb, hopsMax, f.MaxHops)
		hb = appendInt(hb, hopsCurrent, f.CurrentHops)
		b = appendBytes(b, fedEventHops, hb)
	}
	if len(f.HopLimits) > 0 {
		b = appendBytes(b, fedEventHopLimits, f.HopLimits)
	}
	return b
}

type geo struct {
	send, start, stale              int64
	lat, lon, hae, ce, le           float64
	uid, typ, how, other            string
	battery                         int64
	ploc, palt                      string
	speed, course                   float64
	ptpUIDs, ptpCallsigns, missions []string
	access, caveat, releasable      string
	image                           []byte
	feedUID                         string
	missionGUIDs                    []string
}

func UnmarshalFed(b []byte) (*FedEvent, error) {
	event := &FedEvent{}
	err := eachField(b, func(fd field) error {
		switch fd.num {
		case fedEventEvent:
			if fd.wire != wireBytes {
				return ErrWireType
			}
			e, g, err := unmarshalGeo(fd.bytes)
			if err != nil {
				return err
			}
			event.Event, event.FeedUID, event.MissionGUIDs = e, g.feedUID, g.missionGUIDs
		case fedEventContact:
			if fd.wire != wireBytes {
				return ErrWireType
			}
			c := &ContactEntry{}
			if err := eachField(fd.bytes, func(g field) error {
				switch g.num {
				case fedContactOperation:
					c.Operation = int(g.uint())
				case fedContactUID:
					c.UID = g.str()
				case fedContactCallsign:
					c.Callsign = g.str()
				case fedContactPhone:
					c.Phone = g.str()
				case fedContactSip:
					c.Sip = g.str()
				case fedContactDirectConnect:
					c.DirectConnect = g.str()
				}
				return nil
			}); err != nil {
				return err
			}
			event.Contact = c
		case fedEventGroup:
			event.Groups = append(event.Groups, fd.str())
		case fedEventProvenance:
			var p Provenance
			if err := eachField(fd.bytes, func(g field) error {
				switch g.num {
				case provenanceServerID:
					p.ServerID = g.str()
				case provenanceServerName:
					p.ServerName = g.str()
				}
				return nil
			}); err != nil {
				return err
			}
			event.Provenance = append(event.Provenance, p)
		case fedEventHops:
			if err := eachField(fd.bytes, func(g field) error {
				switch g.num {
				case hopsMax:
					event.MaxHops = int64(g.uint())
				case hopsCurrent:
					event.CurrentHops = int64(g.uint())
				}
				return nil
			}); err != nil {
				return err
			}
		case fedEventHopLimits:
			if fd.wire == wireBytes {
				event.HopLimits = append([]byte(nil), fd.bytes...)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return event, nil
}

func unmarshalGeo(b []byte) (*cot.Event, geo, error) {
	var g geo
	err := eachField(b, func(f field) error {
		switch f.num {
		case geoSendTime:
			g.send = int64(f.uint())
		case geoStart:
			g.start = int64(f.uint())
		case geoStale:
			g.stale = int64(f.uint())
		case geoLat:
			g.lat = f.double()
		case geoLon:
			g.lon = f.double()
		case geoHae:
			g.hae = f.double()
		case geoCe:
			g.ce = f.double()
		case geoLe:
			g.le = f.double()
		case geoUID:
			g.uid = f.str()
		case geoType:
			g.typ = f.str()
		case geoHow:
			g.how = f.str()
		case geoOtherDetail:
			g.other = f.str()
		case geoBattery:
			g.battery = int64(int32(f.uint()))
		case geoPrecisionGeopoint:
			g.ploc = f.str()
		case geoPrecisionAltitude:
			g.palt = f.str()
		case geoSpeed:
			g.speed = f.double()
		case geoCourse:
			g.course = f.double()
		case geoImage:
			if f.wire == wireBytes {
				if bl, err := UnmarshalBlob(f.bytes); err == nil && bl.Type == BlobImage {
					g.image = bl.Data
				}
			}
		case geoPtpUIDs:
			g.ptpUIDs = append(g.ptpUIDs, f.str())
		case geoPtpCallsigns:
			g.ptpCallsigns = append(g.ptpCallsigns, f.str())
		case geoFeedUID:
			g.feedUID = f.str()
		case geoMissions:
			g.missions = append(g.missions, f.str())
		case geoAccess:
			g.access = f.str()
		case geoCaveat:
			g.caveat = f.str()
		case geoReleasable:
			g.releasable = f.str()
		case geoMissionGUIDs:
			g.missionGUIDs = append(g.missionGUIDs, f.str())
		}
		return nil
	})
	if err != nil {
		return nil, g, err
	}
	if g.uid == "" {
		return nil, g, cot.ErrNoUID
	}
	if g.typ == "" {
		return nil, g, cot.ErrNoType
	}
	e := &cot.Event{Version: "2.0", UID: g.uid, Type: g.typ, How: g.how,
		Time: fromMillis(
			uint64(max(g.send, 0)),
		), Start: fromMillis(uint64(max(g.start, 0))), Stale: fromMillis(uint64(max(g.stale, 0))),
		Access: g.access, Caveat: g.caveat, Releasable: g.releasable,
		Point: cot.Point{
			Lat: cot.Finite(g.lat, 0),
			Lon: cot.Finite(g.lon, 0),
			Hae: cot.Finite(g.hae, cot.Unknown),
			Ce:  cot.Finite(g.ce, cot.Unknown),
			Le:  cot.Finite(g.le, cot.Unknown),
		}}
	d := xmltree.New("detail")
	if strings.TrimSpace(g.other) != "" {
		if n, err := xmltree.Parse([]byte(g.other)); err == nil {
			if n.Name == "detail" {
				d = n
			} else {
				d.Add(n)
			}
		}
	}
	if d.Child("track") == nil {
		d.AddNew(
			"track",
			"speed",
			cot.FormatFloat(cot.Finite(g.speed, 0)),
			"course",
			cot.FormatFloat(cot.Finite(g.course, 0)),
		)
	}
	if d.Child("status") == nil && g.battery > 0 {
		d.AddNew("status", "battery", strconv.FormatInt(g.battery, 10))
	}
	if d.Child("precisionlocation") == nil && (g.ploc != "" || g.palt != "") {
		pl := d.AddNew("precisionlocation")
		if g.ploc != "" {
			pl.SetAttr("geopointsrc", g.ploc)
		}
		if g.palt != "" {
			pl.SetAttr("altsrc", g.palt)
		}
	}
	if im := d.Child("image"); im != nil && len(g.image) > 0 {
		im.Text = base64.StdEncoding.EncodeToString(g.image)
	}
	e.Detail = d
	if len(e.Dests()) == 0 && (len(g.ptpUIDs) > 0 || len(g.ptpCallsigns) > 0 || len(g.missions) > 0) {
		var dests []cot.Dest
		for _, u := range g.ptpUIDs {
			dests = append(dests, cot.Dest{UID: u})
		}
		for _, c := range g.ptpCallsigns {
			dests = append(dests, cot.Dest{Callsign: c})
		}
		for _, m := range g.missions {
			dests = append(dests, cot.Dest{Mission: m})
		}
		e.SetDests(dests)
	}
	e.Normalize()
	return e, g, nil
}

func FedFrame(payload []byte) []byte {
	n := len(payload)
	out := make([]byte, 4, 4+n)
	out[0], out[1], out[2], out[3] = byte(n>>24), byte(n>>16), byte(n>>8), byte(n)
	return append(out, payload...)
}
