package server

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/media"
	"github.com/grangedevgroup-code/TAK-Backend/GolangTAKServer/internal/pki"
)

const (
	// videoPassLogin is the user name that stands before a pass in a stream address.
	videoPassLogin = "videopass"
	// maxVideoSignInChars is where players made with FFmpeg, ATAK's among them, cut off the part of an address before the @.
	maxVideoSignInChars = 127
	ownVideoPassLife    = 7 * 24 * time.Hour
	sharedVideoPassLife = 24 * time.Hour

	videoPassSignatureBytes = 16
	videoPassKindAt         = videoPassSignatureBytes + 4
	videoPassHolderAt       = videoPassKindAt + 1

	// The kind of a pass says what names its holder.
	videoPassUser        = 'u'
	videoPassCertificate = 'c'
)

var errBadVideoPass = errors.New("the video pass is not valid")

// passHolder is who may use a video pass: a user by name, or the owner of a certificate by its serial number.
type passHolder struct {
	kind byte
	who  []byte
}

// videoPassHolder is how passes name somebody, or nothing for those who get none, such as API tokens.
func (s *Server) videoPassHolder(id *Identity) *passHolder {
	if !id.hasAccount() || id.TokenID != "" {
		return nil
	}
	if id.Cert != nil && s.dir.certOwner(pki.SerialHex(id.Cert)) == id.Name {
		return &passHolder{kind: videoPassCertificate, who: id.Cert.SerialNumber.Bytes()}
	}
	return &passHolder{kind: videoPassUser, who: []byte(id.Name)}
}

// signVideoPass signs a pass to watch one stream, which goes into its address because ATAK never asks for a sign-in, or returns nothing for a name that does not fit.
func (s *Server) signVideoPass(holder *passHolder, stream string, ends time.Time) string {
	raw := make([]byte, videoPassSignatureBytes, videoPassHolderAt+len(holder.who))
	raw = binary.BigEndian.AppendUint32(raw, uint32(ends.Unix()))
	raw = append(append(raw, holder.kind), holder.who...)
	copy(raw, s.videoPassSignature(raw, stream))
	pass := base64.RawURLEncoding.EncodeToString(raw)
	if len(videoPassLogin)+1+len(pass) > maxVideoSignInChars {
		return ""
	}
	return pass
}

// videoPassSignature covers the stream and a user's password, so a pass opens nothing else and ends with a new password.
func (s *Server) videoPassSignature(raw []byte, stream string) []byte {
	stamp := ""
	if raw[videoPassKindAt] == videoPassUser {
		u, _ := s.dir.User(string(raw[videoPassHolderAt:]))
		stamp = passwordStamp(u)
	}
	m := hmac.New(sha256.New, s.tokenKey)
	fmt.Fprintf(m, "%s\n%s\n%s\n", videoPassLogin, stream, stamp)
	m.Write(raw[videoPassSignatureBytes:])
	return m.Sum(nil)[:videoPassSignatureBytes]
}

// videoPassIdentity returns who holds a pass, when it is for this stream and not over.
func (s *Server) videoPassIdentity(pass, stream string) (*Identity, error) {
	raw, err := base64.RawURLEncoding.DecodeString(pass)
	if err != nil || len(raw) <= videoPassHolderAt || !hmac.Equal(raw[:videoPassSignatureBytes], s.videoPassSignature(raw, stream)) {
		return nil, errBadVideoPass
	}
	if ends := binary.BigEndian.Uint32(raw[videoPassSignatureBytes:]); time.Now().Unix() >= int64(ends) {
		return nil, errBadVideoPass
	}
	if raw[videoPassKindAt] == videoPassUser {
		return s.dir.Identity(string(raw[videoPassHolderAt:]), viaPassword)
	}
	cert := &x509.Certificate{SerialNumber: new(big.Int).SetBytes(raw[videoPassHolderAt:])}
	id, err := s.dir.Identity(s.dir.certOwner(pki.SerialHex(cert)), KindTLS)
	if err != nil {
		return nil, err
	}
	id.Cert = cert
	return s.refreshed(id)
}

// ownStream returns the path of the live stream on this server that a feed points to, or nothing.
func (s *Server) ownStream(f VideoFeed) string {
	cfg := s.Config()
	port := cfg.Video.RTSPPort
	switch strings.ToLower(f.Protocol) {
	case "", "rtsp":
	case "rtsps":
		port = cfg.Video.RTSPSPort
	default:
		return ""
	}
	if s.live == nil || port <= 0 || f.Port != port || f.Address == "" || !strings.EqualFold(f.Address, cfg.Address) {
		return ""
	}
	path, err := media.CleanPath(f.Path)
	if err != nil {
		return ""
	}
	return path
}

// watchableFeed is a feed whose address on this server lets the holder of a pass watch without being asked for a sign-in.
func (s *Server) watchableFeed(holder *passHolder, f VideoFeed) VideoFeed {
	return s.feedWithPass(holder, f, ownVideoPassLife)
}

// sharedFeed is a feed as this person shares it, whose address lets the people who get it watch for a day when their groups receive that stream.
func (s *Server) sharedFeed(id *Identity, f VideoFeed) VideoFeed {
	path := s.ownStream(f)
	if path == "" {
		return f
	}
	st, isLive := s.live.reg.Get(path)
	if !isLive {
		return f
	}
	groups := s.streamGroups(st)
	isOutsider := func(group string) bool { return !slices.Contains(groups, group) }
	if len(groups) > 0 && (len(f.Groups) == 0 || slices.ContainsFunc(f.Groups, isOutsider)) {
		return f
	}
	return s.feedWithPass(s.videoPassHolder(id), f, sharedVideoPassLife)
}

func (s *Server) feedWithPass(holder *passHolder, f VideoFeed, life time.Duration) VideoFeed {
	path := s.ownStream(f)
	if holder == nil || path == "" || s.Config().Video.PublicViewing {
		return f
	}
	if pass := s.signVideoPass(holder, path, time.Now().Add(life)); pass != "" {
		f.Address = videoPassLogin + ":" + pass + "@" + f.Address
	}
	return f
}

// withoutVideoPass is a feed without the pass in its address, so that nobody saves theirs for others to use.
func withoutVideoPass(f VideoFeed) VideoFeed {
	if signIn, host, found := strings.Cut(f.Address, "@"); found && strings.HasPrefix(signIn, videoPassLogin+":") {
		f.Address = host
	}
	return f
}

// rtspAuth signs in somebody who sends or watches a stream, and tells later whether that still counts.
func (s *Server) rtspAuth(user, pass string, publish bool, path, remote string) (media.Access, error) {
	video := s.Config().Video
	if user == "" {
		if (publish && video.AnonymousPublish) || (!publish && video.PublicViewing) {
			return media.Access{}, nil
		}
		return media.Access{}, media.ErrUnauthorized
	}
	_, isAccount := s.dir.User(videoPassLogin)
	isPass := user == videoPassLogin && !isAccount && !publish
	var id *Identity
	var err error
	if isPass {
		id, err = s.videoPassIdentity(pass, path)
	} else {
		id, err = s.dir.CheckPassword(remoteIP(remote), user, pass)
	}
	if err != nil || (!publish && !s.maySeeStream(id, path)) {
		return media.Access{}, media.ErrForbidden
	}
	if publish && s.live != nil {
		s.live.publisherGroups.Store(id.Name, s.identityGroups(id))
	}
	return media.Access{User: id.Name, Holds: func() bool {
		now, err := s.refreshed(id)
		return err == nil && (publish || s.maySeeStream(now, path))
	}}, nil
}

func (s *Server) maySeeStream(id *Identity, path string) bool {
	if s.live == nil {
		return true
	}
	st, ok := s.live.reg.Get(path)
	return !ok || s.streamVisible(id, st)
}

// refreshVideo applies a changed, disabled or deleted account to the streams that are sent and watched.
func (s *Server) refreshVideo(name string) {
	lv := s.live
	if lv == nil {
		return
	}
	if id, err := s.dir.Identity(name, viaPassword); err == nil {
		s.regroupStreams(id)
	}
	lv.srv.EndRefused()
	if rtmp := lv.rtmp.Load(); rtmp != nil {
		rtmp.EndRefused()
	}
}

// regroupStreams shows the streams somebody sends to the groups that person is in now.
func (s *Server) regroupStreams(id *Identity) {
	if _, hasPublished := s.live.publisherGroups.Load(id.Name); !hasPublished {
		return
	}
	groups := s.identityGroups(id)
	s.live.publisherGroups.Store(id.Name, groups)
	for _, st := range s.live.reg.List() {
		if st.Publisher != id.Name || isPulled(st) || slices.Equal(groups, s.streamGroups(st)) {
			continue
		}
		st.SetMeta("groups", groups)
		if f, ok := s.videos.Get(streamFeedUID(st.Name)); ok {
			f.Groups = groups
			if err := s.videos.Put(f); err != nil {
				s.log.Warn("could not save the new groups of a live video", "path", st.Name, "err", err)
			}
		}
	}
}

// isPulled reports whether the server fetches a stream itself, so that its publisher is a source and not an account.
func isPulled(st *media.Stream) bool {
	return strings.HasPrefix(st.Source, "pull ") || strings.HasPrefix(st.Source, "udp ")
}

// publisherURL is a stream's address for the people who receive its position, watched in the name of whoever sends it.
func (s *Server) publisherURL(path string) string {
	cfg := s.Config()
	signIn := ""
	if st, ok := s.live.stream(path); ok && !isPulled(st) && !cfg.Video.PublicViewing {
		if id, err := s.dir.Identity(st.Publisher, viaPassword); err == nil {
			if pass := s.signVideoPass(s.videoPassHolder(id), st.Name, time.Now().Add(sharedVideoPassLife)); pass != "" {
				signIn = videoPassLogin + ":" + pass + "@"
			}
		}
	}
	return "rtsp://" + signIn + net.JoinHostPort(cfg.Address, strconv.Itoa(cfg.Video.RTSPPort)) + "/" + path
}
