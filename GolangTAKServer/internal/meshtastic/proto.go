package meshtastic

import (
	"encoding/binary"
	"errors"
	"math"
)

var ErrMalformed = errors.New("meshtastic: malformed message")

const (
	wireVarint  = 0
	wireFixed64 = 1
	wireBytes   = 2
	wireFixed32 = 5
)

type field struct {
	num   int
	wire  int
	u     uint64
	bytes []byte
}

func readVarint(b []byte) (uint64, int, error) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		v |= uint64(b[i]&0x7f) << (7 * uint(i))
		if b[i] < 0x80 {
			return v, i + 1, nil
		}
	}
	return 0, 0, ErrMalformed
}

func fields(b []byte, fn func(f field)) error {
	for len(b) > 0 {
		key, n, err := readVarint(b)
		if err != nil {
			return err
		}
		b = b[n:]
		f := field{num: int(key >> 3), wire: int(key & 7)}
		if f.num <= 0 {
			return ErrMalformed
		}
		switch f.wire {
		case wireVarint:
			v, n, err := readVarint(b)
			if err != nil {
				return err
			}
			f.u = v
			b = b[n:]
		case wireFixed64:
			if len(b) < 8 {
				return ErrMalformed
			}
			f.u = binary.LittleEndian.Uint64(b)
			b = b[8:]
		case wireFixed32:
			if len(b) < 4 {
				return ErrMalformed
			}
			f.u = uint64(binary.LittleEndian.Uint32(b))
			b = b[4:]
		case wireBytes:
			l, n, err := readVarint(b)
			if err != nil {
				return err
			}
			b = b[n:]
			if l > uint64(len(b)) {
				return ErrMalformed
			}
			f.bytes = b[:l]
			b = b[l:]
		default:
			return ErrMalformed
		}
		fn(f)
	}
	return nil
}

func appendVarint(b []byte, v uint64) []byte {
	for v >= 0x80 {
		b = append(b, byte(v&0x7f)|0x80)
		v >>= 7
	}
	return append(b, byte(v))
}

func appendTag(b []byte, num, wire int) []byte { return appendVarint(b, uint64(num)<<3|uint64(wire)) }

func putVarint(b []byte, num int, v uint64) []byte {
	if v == 0 {
		return b
	}
	return appendVarint(appendTag(b, num, wireVarint), v)
}

func putInt32(b []byte, num int, v int32) []byte {
	if v == 0 {
		return b
	}
	return appendVarint(appendTag(b, num, wireVarint), uint64(int64(v)))
}

func putFixed32(b []byte, num int, v uint32) []byte {
	if v == 0 {
		return b
	}
	return binary.LittleEndian.AppendUint32(appendTag(b, num, wireFixed32), v)
}

func putFixed32Always(b []byte, num int, v uint32) []byte {
	return binary.LittleEndian.AppendUint32(appendTag(b, num, wireFixed32), v)
}

func putBytes(b []byte, num int, v []byte) []byte {
	if len(v) == 0 {
		return b
	}
	b = appendTag(b, num, wireBytes)
	b = appendVarint(b, uint64(len(v)))
	return append(b, v...)
}

func putString(b []byte, num int, s string) []byte { return putBytes(b, num, []byte(s)) }

func putBool(b []byte, num int, v bool) []byte {
	if !v {
		return b
	}
	return append(appendTag(b, num, wireVarint), 1)
}

type Envelope struct {
	Packet    *Packet
	ChannelID string
	GatewayID string
}

type Packet struct {
	From      uint32
	To        uint32
	Channel   uint32
	ID        uint32
	RxTime    uint32
	HopLimit  uint32
	HopStart  uint32
	WantAck   bool
	ViaMQTT   bool
	Encrypted []byte
	Decoded   *Data
}

type Data struct {
	Portnum   uint32
	Payload   []byte
	Dest      uint32
	Source    uint32
	RequestID uint32
	ReplyID   uint32
	Emoji     uint32
}

type Position struct {
	HasPosition bool
	LatI        int32
	LonI        int32
	Altitude    int32
	HasAltitude bool
	Time        uint32
	GroundSpeed uint32
	HasSpeed    bool
	GroundTrack uint32
	HasTrack    bool
	Sats        uint32
}

type User struct {
	ID        string
	LongName  string
	ShortName string
	HWModel   uint32
	Role      uint32
}

type DeviceMetrics struct {
	Battery    uint32
	HasBattery bool
	Voltage    float32
	Uptime     uint32
}

type TAKPacket struct {
	Compressed     bool
	Callsign       string
	DeviceCallsign string
	Role           uint32
	Team           uint32
	Battery        uint32
	PLI            *PLI
	Chat           *GeoChat
	Detail         []byte
}

type PLI struct {
	LatI     int32
	LonI     int32
	Altitude int32
	Speed    uint32
	Course   uint32
}

type GeoChat struct {
	Message    string
	To         string
	ToCallsign string
}

func ParseEnvelope(b []byte) (*Envelope, error) {
	e := &Envelope{}
	var perr error
	err := fields(b, func(f field) {
		switch f.num {
		case envelopePacket:
			if f.wire == wireBytes {
				e.Packet, perr = ParsePacket(f.bytes)
			}
		case envelopeChannelID:
			e.ChannelID = string(f.bytes)
		case envelopeGatewayID:
			e.GatewayID = string(f.bytes)
		}
	})
	if err != nil {
		return nil, err
	}
	if perr != nil {
		return nil, perr
	}
	if e.Packet == nil {
		return nil, ErrMalformed
	}
	return e, nil
}

func (e *Envelope) Marshal() []byte {
	var b []byte
	if e.Packet != nil {
		b = putBytes(b, envelopePacket, e.Packet.Marshal())
	}
	b = putString(b, envelopeChannelID, e.ChannelID)
	return putString(b, envelopeGatewayID, e.GatewayID)
}

func ParsePacket(b []byte) (*Packet, error) {
	p := &Packet{}
	var derr error
	err := fields(b, func(f field) {
		switch f.num {
		case packetFrom:
			p.From = uint32(f.u)
		case packetTo:
			p.To = uint32(f.u)
		case packetChannel:
			p.Channel = uint32(f.u)
		case packetDecoded:
			if f.wire == wireBytes {
				p.Decoded, derr = ParseData(f.bytes)
			}
		case packetEncrypted:
			p.Encrypted = append([]byte(nil), f.bytes...)
		case packetID:
			p.ID = uint32(f.u)
		case packetRxTime:
			p.RxTime = uint32(f.u)
		case packetHopLimit:
			p.HopLimit = uint32(f.u)
		case packetWantAck:
			p.WantAck = f.u != 0
		case packetViaMQTT:
			p.ViaMQTT = f.u != 0
		case packetHopStart:
			p.HopStart = uint32(f.u)
		}
	})
	if err != nil {
		return nil, err
	}
	return p, derr
}

func (p *Packet) Marshal() []byte {
	var b []byte
	b = putFixed32Always(b, packetFrom, p.From)
	b = putFixed32Always(b, packetTo, p.To)
	b = putVarint(b, packetChannel, uint64(p.Channel))
	if p.Decoded != nil {
		b = putBytes(b, packetDecoded, p.Decoded.Marshal())
	} else {
		b = putBytes(b, packetEncrypted, p.Encrypted)
	}
	b = putFixed32(b, packetID, p.ID)
	b = putFixed32(b, packetRxTime, p.RxTime)
	b = putVarint(b, packetHopLimit, uint64(p.HopLimit))
	b = putBool(b, packetWantAck, p.WantAck)
	b = putBool(b, packetViaMQTT, p.ViaMQTT)
	return putVarint(b, packetHopStart, uint64(p.HopStart))
}

func ParseData(b []byte) (*Data, error) {
	d := &Data{}
	err := fields(b, func(f field) {
		switch f.num {
		case dataPortnum:
			d.Portnum = uint32(f.u)
		case dataPayload:
			d.Payload = append([]byte(nil), f.bytes...)
		case dataDest:
			d.Dest = uint32(f.u)
		case dataSource:
			d.Source = uint32(f.u)
		case dataRequestID:
			d.RequestID = uint32(f.u)
		case dataReplyID:
			d.ReplyID = uint32(f.u)
		case dataEmoji:
			d.Emoji = uint32(f.u)
		}
	})
	return d, err
}

func (d *Data) Marshal() []byte {
	var b []byte
	b = putVarint(b, dataPortnum, uint64(d.Portnum))
	b = putBytes(b, dataPayload, d.Payload)
	b = putFixed32(b, dataDest, d.Dest)
	b = putFixed32(b, dataSource, d.Source)
	b = putFixed32(b, dataRequestID, d.RequestID)
	b = putFixed32(b, dataReplyID, d.ReplyID)
	return putFixed32(b, dataEmoji, d.Emoji)
}

func ParsePosition(b []byte) (*Position, error) {
	p := &Position{}
	hasLat, hasLon := false, false
	err := fields(b, func(f field) {
		switch f.num {
		case positionLatitude:
			p.LatI, hasLat = int32(uint32(f.u)), true
		case positionLongitude:
			p.LonI, hasLon = int32(uint32(f.u)), true
		case positionAltitude:
			p.Altitude, p.HasAltitude = int32(f.u), true
		case positionTime:
			p.Time = uint32(f.u)
		case positionGroundSpeed:
			p.GroundSpeed, p.HasSpeed = uint32(f.u), true
		case positionGroundTrack:
			p.GroundTrack, p.HasTrack = uint32(f.u), true
		case positionSatsInView:
			p.Sats = uint32(f.u)
		}
	})
	p.HasPosition = hasLat && hasLon && !(p.LatI == 0 && p.LonI == 0)
	return p, err
}

// Meshtastic positions are integers in units of 1e-7 degrees.
const PositionUnitsPerDegree = 1e7

// Ground track is in hundredths of a degree, and values past a full turn come from firmware that sends 1e-5 degrees.
const (
	trackUnitsPerDegree       = 100
	legacyTrackUnitsPerDegree = 1e5
	maxTrackUnits             = 360 * trackUnitsPerDegree
)

func (p *Position) Lat() float64 { return float64(p.LatI) / PositionUnitsPerDegree }

func (p *Position) Lon() float64 { return float64(p.LonI) / PositionUnitsPerDegree }

func (p *Position) Course() (float64, bool) {
	if !p.HasTrack {
		return 0, false
	}
	if p.GroundTrack > maxTrackUnits {
		return math.Mod(float64(p.GroundTrack)/legacyTrackUnitsPerDegree, 360), true
	}
	return math.Mod(float64(p.GroundTrack)/trackUnitsPerDegree, 360), true
}

func (p *Position) Marshal() []byte {
	var b []byte
	b = putFixed32Always(b, positionLatitude, uint32(p.LatI))
	b = putFixed32Always(b, positionLongitude, uint32(p.LonI))
	b = putInt32(b, positionAltitude, p.Altitude)
	b = putFixed32(b, positionTime, p.Time)
	b = putVarint(b, positionGroundSpeed, uint64(p.GroundSpeed))
	return putVarint(b, positionGroundTrack, uint64(p.GroundTrack))
}

func ParseUser(b []byte) (*User, error) {
	u := &User{}
	err := fields(b, func(f field) {
		switch f.num {
		case userID:
			u.ID = string(f.bytes)
		case userLongName:
			u.LongName = string(f.bytes)
		case userShortName:
			u.ShortName = string(f.bytes)
		case userHWModel:
			u.HWModel = uint32(f.u)
		case userRole:
			u.Role = uint32(f.u)
		}
	})
	return u, err
}

func (u *User) Marshal() []byte {
	var b []byte
	b = putString(b, userID, u.ID)
	b = putString(b, userLongName, u.LongName)
	b = putString(b, userShortName, u.ShortName)
	b = putVarint(b, userHWModel, uint64(u.HWModel))
	return putVarint(b, userRole, uint64(u.Role))
}

func ParseDeviceMetrics(telemetry []byte) (*DeviceMetrics, error) {
	var dm *DeviceMetrics
	var inner error
	err := fields(telemetry, func(f field) {
		if f.num != telemetryDeviceMetrics || f.wire != wireBytes {
			return
		}
		dm = &DeviceMetrics{}
		inner = fields(f.bytes, func(g field) {
			switch g.num {
			case deviceMetricsBattery:
				dm.Battery, dm.HasBattery = uint32(g.u), true
			case deviceMetricsVoltage:
				dm.Voltage = math.Float32frombits(uint32(g.u))
			case deviceMetricsUptime:
				dm.Uptime = uint32(g.u)
			}
		})
	})
	if err != nil {
		return nil, err
	}
	return dm, inner
}

func ParseTAK(b []byte) (*TAKPacket, error) {
	t := &TAKPacket{}
	var inner error
	sub := func(raw []byte, fn func(f field)) {
		if err := fields(raw, fn); err != nil {
			inner = err
		}
	}
	err := fields(b, func(f field) {
		switch f.num {
		case takPacketCompressed:
			t.Compressed = f.u != 0
		case takPacketContact:
			sub(f.bytes, func(g field) {
				switch g.num {
				case takContactCallsign:
					t.Callsign = string(g.bytes)
				case takContactDeviceCallsign:
					t.DeviceCallsign = string(g.bytes)
				}
			})
		case takPacketGroup:
			sub(f.bytes, func(g field) {
				switch g.num {
				case takGroupRole:
					t.Role = uint32(g.u)
				case takGroupTeam:
					t.Team = uint32(g.u)
				}
			})
		case takPacketStatus:
			sub(f.bytes, func(g field) {
				if g.num == takStatusBattery {
					t.Battery = uint32(g.u)
				}
			})
		case takPacketPLI:
			t.PLI = &PLI{}
			sub(f.bytes, func(g field) {
				switch g.num {
				case takPLILatitude:
					t.PLI.LatI = int32(uint32(g.u))
				case takPLILongitude:
					t.PLI.LonI = int32(uint32(g.u))
				case takPLIAltitude:
					t.PLI.Altitude = int32(g.u)
				case takPLISpeed:
					t.PLI.Speed = uint32(g.u)
				case takPLICourse:
					t.PLI.Course = uint32(g.u)
				}
			})
		case takPacketChat:
			t.Chat = &GeoChat{}
			sub(f.bytes, func(g field) {
				switch g.num {
				case takChatMessage:
					t.Chat.Message = string(g.bytes)
				case takChatTo:
					t.Chat.To = string(g.bytes)
				case takChatToCallsign:
					t.Chat.ToCallsign = string(g.bytes)
				}
			})
		case takPacketDetail:
			t.Detail = append([]byte(nil), f.bytes...)
		}
	})
	if err != nil {
		return nil, err
	}
	return t, inner
}

func (t *TAKPacket) Marshal() []byte {
	var b []byte
	b = putBool(b, takPacketCompressed, t.Compressed)
	var contact []byte
	contact = putString(contact, takContactCallsign, t.Callsign)
	contact = putString(contact, takContactDeviceCallsign, t.DeviceCallsign)
	b = putBytes(b, takPacketContact, contact)
	var group []byte
	group = putVarint(group, takGroupRole, uint64(t.Role))
	group = putVarint(group, takGroupTeam, uint64(t.Team))
	b = putBytes(b, takPacketGroup, group)
	if t.Battery > 0 {
		b = putBytes(b, takPacketStatus, putVarint(nil, takStatusBattery, uint64(t.Battery)))
	}
	if t.PLI != nil {
		var p []byte
		p = putFixed32Always(p, takPLILatitude, uint32(t.PLI.LatI))
		p = putFixed32Always(p, takPLILongitude, uint32(t.PLI.LonI))
		p = putInt32(p, takPLIAltitude, t.PLI.Altitude)
		p = putVarint(p, takPLISpeed, uint64(t.PLI.Speed))
		p = putVarint(p, takPLICourse, uint64(t.PLI.Course))
		b = putBytes(b, takPacketPLI, p)
	} else if t.Chat != nil {
		var c []byte
		c = putString(c, takChatMessage, t.Chat.Message)
		c = putString(c, takChatTo, t.Chat.To)
		c = putString(c, takChatToCallsign, t.Chat.ToCallsign)
		b = putBytes(b, takPacketChat, c)
	} else if len(t.Detail) > 0 {
		b = putBytes(b, takPacketDetail, t.Detail)
	}
	return b
}
