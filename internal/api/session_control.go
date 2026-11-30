// session_control.go implements the remote-control routes of docs/contract/
// specs/session-control.md: the dashboard (and any client with the "cast to
// another device" surface) telling another session what to do. Every one of
// them answers 204 and pushes the command over the target session's /socket
// connection — the frame is the observable result, not the response body.
//
// Permission is not the administrator flag (session.control.R1): a caller may
// address a session they are in (as its primary user or as an attached one),
// any session without a user, and any session at all when the caller is an API
// key; anything else needs EnableRemoteControlOfOtherUsers in their own policy.
package api

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"

	"github.com/rafaelvieiras/tinyfin/internal/storage"
)

// generalCommandTypes is every value the reference server's
// GeneralCommandType enumeration accepts, in its own order. A value outside
// this list is a 400 (session.control.R5), which is how the model binding
// behaves there.
var generalCommandTypes = []string{
	"MoveUp", "MoveDown", "MoveLeft", "MoveRight", "PageUp", "PageDown",
	"PreviousLetter", "NextLetter", "ToggleOsd", "ToggleContextMenu", "Select",
	"Back", "TakeScreenshot", "SendKey", "SendString", "GoHome", "GoToSettings",
	"VolumeUp", "VolumeDown", "Mute", "Unmute", "ToggleMute", "SetVolume",
	"SetAudioStreamIndex", "SetSubtitleStreamIndex", "ToggleFullscreen",
	"DisplayContent", "GoToSearch", "DisplayMessage", "SetRepeatMode",
	"ChannelUp", "ChannelDown", "Guide", "ToggleStats", "PlayMediaSource",
	"PlayTrailers", "SetShuffleQueue", "PlayState", "PlayNext", "ToggleOsdMenu",
	"Play", "SetMaxStreamingBitrate", "SetPlaybackOrder",
}

// playstateCommands is every PlaystateCommand value (session.control.R11).
var playstateCommands = []string{
	"Stop", "Pause", "Unpause", "NextTrack", "PreviousTrack", "Seek",
	"Rewind", "FastForward", "PlayPause",
}

// playCommands is every PlayCommand value (session.control.R8).
var playCommands = []string{"PlayNow", "PlayNext", "PlayLast", "PlayInstantMix", "PlayShuffle"}

// generalCommandDto is the pushed GeneralCommand payload. ControllingUserId is
// the caller's own account, except on the two routes the reference builds the
// command itself for (a message and a display request), where it is the all-zero
// id — measured there, and asserted by the scenarios.
type generalCommandDto struct {
	Name              string            `json:"Name"`
	ControllingUserID string            `json:"ControllingUserId"`
	Arguments         map[string]string `json:"Arguments"`
}

// playRequestDto is the pushed Play payload: the resolved item ids plus every
// optional member the request carried, in the reference's own order.
type playRequestDto struct {
	ItemIDs             []string `json:"ItemIds"`
	StartPositionTicks  *int64   `json:"StartPositionTicks,omitempty"`
	PlayCommand         string   `json:"PlayCommand"`
	ControllingUserID   string   `json:"ControllingUserId"`
	SubtitleStreamIndex *int     `json:"SubtitleStreamIndex,omitempty"`
	AudioStreamIndex    *int     `json:"AudioStreamIndex,omitempty"`
	MediaSourceID       string   `json:"MediaSourceId,omitempty"`
	StartIndex          *int     `json:"StartIndex,omitempty"`
}

// playstateRequestDto is the pushed Playstate payload.
type playstateRequestDto struct {
	Command           string `json:"Command"`
	SeekPositionTicks *int64 `json:"SeekPositionTicks,omitempty"`
	ControllingUserID string `json:"ControllingUserId"`
}

// handleSessionMessage is POST /Sessions/{sessionId}/Message — a toast on the
// target's screen (session.control.R4).
func (s *Server) handleSessionMessage(w http.ResponseWriter, r *http.Request) {
	target, _, ok := s.sessionControlTarget(w, r)
	if !ok {
		return
	}

	var req struct {
		Header    *string `json:"Header"`
		Text      string  `json:"Text"`
		TimeoutMs *int64  `json:"TimeoutMs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeInvalidBody(w)
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		writeValidationProblem(w, "Text", "The Text field is required.")
		return
	}

	args := map[string]string{"Header": "Message from Server", "Text": req.Text}
	if req.Header != nil && strings.TrimSpace(*req.Header) != "" {
		args["Header"] = *req.Header
	}
	if req.TimeoutMs != nil {
		args["TimeoutMs"] = strconv.FormatInt(*req.TimeoutMs, 10)
	}

	// session.control.R4: the reference leaves the controlling user at the
	// all-zero id on this route.
	s.pushGeneralCommand(r.Context(), target, generalCommandDto{
		Name:              "DisplayMessage",
		ControllingUserID: zeroUserIDHex,
		Arguments:         args,
	})
	w.WriteHeader(http.StatusNoContent)
}

// handleSessionViewing is POST /Sessions/{sessionId}/Viewing — "show this on
// that device" (session.control.R7).
func (s *Server) handleSessionViewing(w http.ResponseWriter, r *http.Request) {
	target, _, ok := s.sessionControlTarget(w, r)
	if !ok {
		return
	}

	q := caseInsensitiveQuery(r)
	itemType, itemID, itemName := q.Get("itemtype"), q.Get("itemid"), q.Get("itemname")
	for _, missing := range []struct{ name, value string }{
		{"itemType", itemType}, {"itemId", itemID}, {"itemName", itemName},
	} {
		if missing.value == "" {
			writeValidationProblem(w, missing.name, "The value cannot be null or empty.")
			return
		}
	}

	s.pushGeneralCommand(r.Context(), target, generalCommandDto{
		Name:              "DisplayContent",
		ControllingUserID: zeroUserIDHex,
		Arguments: map[string]string{
			"ItemId":   itemID,
			"ItemName": itemName,
			"ItemType": itemType,
		},
	})
	w.WriteHeader(http.StatusNoContent)
}

// handleSessionGeneralCommand serves POST /Sessions/{sessionId}/Command/{command}
// and POST /Sessions/{sessionId}/System/{command} — the same operation under two
// spellings (session.control.R5).
func (s *Server) handleSessionGeneralCommand(w http.ResponseWriter, r *http.Request) {
	target, ac, ok := s.sessionControlTarget(w, r)
	if !ok {
		return
	}

	command, valid := canonicalGeneralCommand(r.PathValue("command"))
	if !valid {
		writeValidationProblem(w, "command", "The value is not a known command.")
		return
	}

	s.pushGeneralCommand(r.Context(), target, generalCommandDto{
		Name:              command,
		ControllingUserID: commandController(r.Context(), ac),
		Arguments:         map[string]string{},
	})
	w.WriteHeader(http.StatusNoContent)
}

// handleSessionCommandFull is POST /Sessions/{sessionId}/Command — the whole
// command in the body, arguments included (session.control.R6).
func (s *Server) handleSessionCommandFull(w http.ResponseWriter, r *http.Request) {
	target, ac, ok := s.sessionControlTarget(w, r)
	if !ok {
		return
	}

	var command generalCommandDto
	if err := json.NewDecoder(r.Body).Decode(&command); err != nil {
		writeInvalidBody(w)
		return
	}
	canonical, valid := canonicalGeneralCommand(command.Name)
	if !valid {
		writeValidationProblem(w, "Name", "The value is not a known command.")
		return
	}
	if command.Arguments == nil {
		command.Arguments = map[string]string{}
	}
	// session.control.R6: whatever the body claimed is overwritten with the
	// caller's own account (the all-zero id for an API key).
	command.Name = canonical
	command.ControllingUserID = commandController(r.Context(), ac)

	s.pushGeneralCommand(r.Context(), target, command)
	w.WriteHeader(http.StatusNoContent)
}

// handleSessionPlay is POST /Sessions/{sessionId}/Playing (session.control.R8).
func (s *Server) handleSessionPlay(w http.ResponseWriter, r *http.Request) {
	target, ac, ok := s.sessionControlTarget(w, r)
	if !ok {
		return
	}

	q := caseInsensitiveQuery(r)
	playCommand, valid := canonicalPlayCommand(q.Get("playcommand"))
	if !valid {
		writeValidationProblem(w, "playCommand", "The value is not a known play command.")
		return
	}

	items, ok := s.resolvePlayItems(w, r, target, parseGUIDList(q["itemids"]))
	if !ok {
		return
	}

	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, string(item.ID))
	}

	switch playCommand {
	case "PlayShuffle":
		// session.control.R9: the reference shuffles and sends it as PlayNow.
		rand.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
		playCommand = "PlayNow"
	case "PlayInstantMix":
		// The mix is drawn from the seed's own tracks; with no seed there is
		// nothing to mix and the empty list is pushed as PlayNow, like the
		// reference's own translation.
		ids = s.instantMixIDs(r, target, items)
		if ids == nil {
			// A mix with no seed is an empty list on the wire, never null: the
			// member is always present and always an array (session.control.R8).
			ids = []string{}
		}
		playCommand = "PlayNow"
	}

	req := playRequestDto{
		ItemIDs:           ids,
		PlayCommand:       playCommand,
		ControllingUserID: commandController(r.Context(), ac),
	}
	if v := q.Get("startpositionticks"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			req.StartPositionTicks = &n
		}
	}
	if v := q.Get("mediasourceid"); v != "" {
		req.MediaSourceID = v
	}
	if n, ok := intQuery(q, "audiostreamindex"); ok {
		req.AudioStreamIndex = &n
	}
	if n, ok := intQuery(q, "subtitlestreamindex"); ok {
		req.SubtitleStreamIndex = &n
	}
	if n, ok := intQuery(q, "startindex"); ok {
		req.StartIndex = &n
	}

	s.hub.sendToDevice(r.Context(), target.deviceID, "Play", req)
	w.WriteHeader(http.StatusNoContent)
}

// handleSessionPlaystate is POST /Sessions/{sessionId}/Playing/{command}
// (session.control.R11).
func (s *Server) handleSessionPlaystate(w http.ResponseWriter, r *http.Request) {
	target, ac, ok := s.sessionControlTarget(w, r)
	if !ok {
		return
	}

	command, valid := canonicalPlaystateCommand(r.PathValue("command"))
	if !valid {
		writeValidationProblem(w, "command", "The value is not a known play state command.")
		return
	}

	req := playstateRequestDto{Command: command, ControllingUserID: commandController(r.Context(), ac)}
	// session.control.R11: a body-supplied controlling user is only kept for an
	// API-key caller; a real caller's own account always wins.
	if ac.IsAPIKey {
		if raw := caseInsensitiveQuery(r).Get("controllinguserid"); raw != "" {
			if id, ok := normalizeGUID(raw); ok {
				req.ControllingUserID = id
			}
		}
	}
	if command == "Seek" {
		if raw := caseInsensitiveQuery(r).Get("seekpositionticks"); raw != "" {
			if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
				req.SeekPositionTicks = &n
			}
		}
	}

	s.hub.sendToDevice(r.Context(), target.deviceID, "Playstate", req)
	w.WriteHeader(http.StatusNoContent)
}

// handleSessionAddUser is POST /Sessions/{sessionId}/User/{userId}
// (session.control.R12, R13).
func (s *Server) handleSessionAddUser(w http.ResponseWriter, r *http.Request) {
	target, ac, ok := s.sessionControlTarget(w, r)
	if !ok {
		return
	}

	userID, ok := parseUserGUID(r.PathValue("userId"))
	if !ok {
		writeInvalidID(w, "userId", r.PathValue("userId"))
		return
	}
	// session.control.R13: attaching somebody else is an administrator's act —
	// the session writes playback progress into every attached account.
	if userID != ac.User.ID && !ac.User.IsAdministrator {
		writeSessionError(w, http.StatusForbidden)
		return
	}

	user, err := s.store.GetUser(r.Context(), userID)
	if err != nil {
		writeBadRequest(w)
		return
	}

	found, primary, already := s.sessions.addAdditionalUser(target.id, sessionUserDto{
		UserID:   string(user.ID),
		UserName: user.Name,
	})
	if !found {
		writeSessionError(w, http.StatusNotFound)
		return
	}
	if primary {
		writeBadRequest(w)
		return
	}
	_ = already // an account already attached is a 204 no-op (session.control.R12)
	w.WriteHeader(http.StatusNoContent)
}

// handleSessionRemoveUser is DELETE /Sessions/{sessionId}/User/{userId}
// (session.control.R12).
func (s *Server) handleSessionRemoveUser(w http.ResponseWriter, r *http.Request) {
	target, _, ok := s.sessionControlTarget(w, r)
	if !ok {
		return
	}

	userID, ok := parseUserGUID(r.PathValue("userId"))
	if !ok {
		writeInvalidID(w, "userId", r.PathValue("userId"))
		return
	}

	found, primary := s.sessions.removeAdditionalUser(target.id, string(userID))
	if !found {
		writeSessionError(w, http.StatusNotFound)
		return
	}
	if primary {
		writeBadRequest(w)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// sessionControlTarget resolves the addressed session and enforces who may
// drive it (session.control.R1, R2).
func (s *Server) sessionControlTarget(w http.ResponseWriter, r *http.Request) (sessionSummary, *AuthContext, bool) {
	ac, _ := AuthFromContext(r.Context())
	if ac == nil || !ac.Authenticated {
		w.WriteHeader(http.StatusUnauthorized)
		return sessionSummary{}, nil, false
	}

	target, found := s.sessions.find(r.PathValue("sessionId"))
	if !found {
		writeSessionError(w, http.StatusNotFound)
		return sessionSummary{}, nil, false
	}
	if !s.canControlSession(ac, target) {
		writeSessionError(w, http.StatusForbidden)
		return sessionSummary{}, nil, false
	}
	return target, ac, true
}

// canControlSession is session.control.R1's whole rule.
func (s *Server) canControlSession(ac *AuthContext, target sessionSummary) bool {
	if ac.IsAPIKey || target.userID == "" {
		return true
	}
	if target.userID == string(ac.User.ID) {
		return true
	}
	for _, u := range target.additionalUsers {
		if u.UserID == string(ac.User.ID) {
			return true
		}
	}
	return storedUserPolicy(ac.User).EnableRemoteControlOfOtherUsers
}

// pushGeneralCommand sends one GeneralCommand to every connection of the target
// device.
func (s *Server) pushGeneralCommand(ctx context.Context, target sessionSummary, command generalCommandDto) {
	s.hub.sendToDevice(ctx, target.deviceID, "GeneralCommand", command)
}

// writeSessionError answers with the reference's own generic failure text: the
// control routes do not use problem documents for 404/403 (session.control.R2).
func writeSessionError(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write([]byte("Error processing request."))
}

// callerUserID is the account a pushed command names as its controller: the
// caller's own, or the all-zero id for an API key (which belongs to no user).
func commandController(ctx context.Context, ac *AuthContext) string {
	if ac == nil || ac.IsAPIKey {
		// An API key belongs to no user, and the reference sends the all-zero
		// id in that case.
		return zeroUserIDHex
	}
	if id := callerUserID(ctx); id != "" {
		return string(id)
	}
	return zeroUserIDHex
}

// canonicalGeneralCommand matches a command name case-insensitively against the
// enumeration and answers it in its canonical spelling.
func canonicalGeneralCommand(raw string) (string, bool) {
	return canonicalEnum(strings.TrimSpace(raw), generalCommandTypes...)
}

func canonicalPlaystateCommand(raw string) (string, bool) {
	return canonicalEnum(strings.TrimSpace(raw), playstateCommands...)
}

// canonicalPlayCommand answers the play command of a request; an absent one is
// PlayNow, the enumeration's own zero value (session.control.R8).
func canonicalPlayCommand(raw string) (string, bool) {
	if strings.TrimSpace(raw) == "" {
		return "PlayNow", true
	}
	return canonicalEnum(strings.TrimSpace(raw), playCommands...)
}

// guidList parses a comma-separated (and/or repeated) list of item ids, keeping
// the ones that are well formed. Invalid entries are dropped rather than
// refused: the reference's collection binder does the same, so a client with one
// stale id still gets its command through.
func parseGUIDList(values []string) []string {
	var ids []string
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if id, ok := normalizeGUID(part); ok {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// resolvePlayItems turns the requested ids into the items a play command
// carries: unknown ids are dropped, a folder becomes its leaf descendants
// ordered by sort name, and any item the target session's own user may not read
// refuses the whole call (session.control.R10).
func (s *Server) resolvePlayItems(w http.ResponseWriter, r *http.Request, target sessionSummary, ids []string) ([]storage.Item, bool) {
	ctx := r.Context()
	var items []storage.Item
	for _, id := range ids {
		item, err := s.store.GetItem(ctx, storage.ItemID(id))
		if err != nil {
			continue
		}
		if isFolderType(item.Type) {
			page, err := s.store.QueryItems(ctx, storage.ItemFilter{
				ParentID:  &item.ID,
				Recursive: true,
				SortBy:    []storage.SortField{{By: storage.SortByName}},
				Limit:     10000,
			})
			if err == nil {
				for _, child := range page.Items {
					if !isFolderType(child.Type) {
						items = append(items, child)
					}
				}
			}
			continue
		}
		items = append(items, item)
	}

	if target.userID != "" {
		user, err := s.store.GetUser(ctx, storage.UserID(target.userID))
		if err == nil {
			scope, err := s.itemsScopeFor(ctx, user)
			if err == nil {
				for _, item := range items {
					if !s.itemReadable(ctx, scope, item) {
						writeJSON(w, http.StatusBadRequest, user.Name+" is not allowed to play media.")
						return nil, false
					}
				}
			}
		}
	}
	return items, true
}

// instantMixIDs builds the instant mix of the resolved items for PlayInstantMix
// (session.control.R9). With no playable seed the answer is empty, and the
// command still goes out — the reference's own translation has nothing else to
// send either.
func (s *Server) instantMixIDs(r *http.Request, target sessionSummary, items []storage.Item) []string {
	ctx := r.Context()
	user, err := s.store.GetUser(ctx, storage.UserID(target.userID))
	if err != nil {
		return nil
	}
	scope, err := s.itemsScopeFor(ctx, user)
	if err != nil {
		return nil
	}

	var seed []storage.Item
	for _, item := range items {
		seed = append(seed, s.mixSeedTracks(r, scope, item)...)
	}
	pool, err := s.mixPool(r, scope, seed, nil)
	if err != nil || len(pool) == 0 {
		return nil
	}
	ids := make([]string, 0, len(pool))
	for _, item := range pool {
		ids = append(ids, string(item.ID))
	}
	return ids
}

// intQuery reads an optional integer query member, reporting whether the request
// carried one that parses.
func intQuery(q map[string][]string, name string) (int, bool) {
	values, ok := q[name]
	if !ok || len(values) == 0 || strings.TrimSpace(values[0]) == "" {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimSpace(values[0]))
	if err != nil {
		return 0, false
	}
	return n, true
}
