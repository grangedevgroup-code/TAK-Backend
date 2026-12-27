package server

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"sync"
)

const maxSequencesPerUser = 1000

var errTooManySequences = fmt.Errorf("you already started %d sequences; use one of them", maxSequencesPerUser)

// sequences count up under names that clients choose.
type sequences struct {
	mu      sync.Mutex
	last    map[string]int
	started map[string]int
}

// next counts a sequence up by one, and starts it when this user may start another one.
func (q *sequences) next(name, user string) (int, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.last == nil {
		q.last, q.started = map[string]int{}, map[string]int{}
	}
	if q.last[name] == 0 {
		if q.started[user] >= maxSequencesPerUser {
			return 0, errTooManySequences
		}
		q.started[user]++
	}
	q.last[name]++
	return q.last[name], nil
}

func (s *Server) nextInSequence(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("key")
	if len(name) > maxSettingKeyChars {
		apiError(w, http.StatusBadRequest, errors.New("the name of a sequence has up to 256 characters"))
		return
	}
	n, err := s.seq.next(name, accountName(identityOf(r)))
	if err != nil {
		apiError(w, http.StatusConflict, err)
		return
	}
	writeText(w, http.StatusOK, strconv.Itoa(n))
}
