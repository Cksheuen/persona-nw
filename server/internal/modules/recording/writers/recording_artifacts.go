package writers

import (
	"bytes"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

// ArtifactUpsert stores or merges a shared online-meeting artifact (magic-share document or in-meeting chat
// image, file, or link) on recording rawID. It deduplicates by ID, ShareID, or canonical URL so repeated
// event polls and restart recovery never create duplicate entries.
// material is true when a new artifact was created or a minutes-relevant field (title, URL, content,
// caption, note, image, or unreadable reason) changed.
func (e *engine) ArtifactUpsert(rawID string, in ArtifactUpsert) (Artifact, bool, error) {
	r, err := e.Store.photosRecording(rawID)
	if err != nil {
		return Artifact{}, false, err
	}
	cleaned, err := checkArtifact(in)
	if err != nil {
		return Artifact{}, false, err
	}
	art, revMoved, material, err := e.artifactUpsert(string(r.ID), cleaned, time.Now())
	if err != nil {
		return Artifact{}, false, err
	}
	if revMoved {
		e.meetingChanged(string(r.ID), []string{PartArtifacts})
	}
	return art, material, nil
}

// Artifacts returns recording rawID's listed shared artifacts, oldest first, with Cited set from its current
// minutes, and PartArtifacts' revision.
func (e *engine) Artifacts(rawID string) ([]Artifact, int64, error) {
	e.Store.recMu.Lock()
	defer e.Store.recMu.Unlock()
	r, err := e.Store.photosRecording(rawID)
	if err != nil {
		return nil, 0, err
	}
	b, err := e.Store.readArtifacts(string(r.ID))
	if err != nil {
		return nil, 0, err
	}
	cited := e.Store.citedArtifacts(string(r.ID))
	out := make([]Artifact, 0, len(b.Artifacts))
	for _, a := range b.Artifacts {
		out = append(out, a.Artifact(cited))
	}
	return out, b.Rev, nil
}

// ArtifactsRev returns PartArtifacts' revision for recording rawID (0 when none or unreadable).
func (e *engine) ArtifactsRev(rawID string) int64 {
	id, ok := RecordingID(rawID)
	if !ok {
		return 0
	}
	e.Store.recMu.Lock()
	defer e.Store.recMu.Unlock()
	b, err := e.Store.readArtifacts(id)
	if err != nil {
		return 0
	}
	return b.Rev
}

// ArtifactTexts returns the words and metadata of recording rawID's shared artifacts, oldest first.
func (e *engine) ArtifactTexts(rawID string) []ArtifactText {
	id, ok := RecordingID(rawID)
	if !ok {
		return nil
	}
	b, err := e.Store.readArtifacts(id)
	if err != nil {
		return nil
	}
	out := make([]ArtifactText, 0, len(b.Artifacts))
	for _, a := range b.Artifacts {
		out = append(out, a.Words())
	}
	return out
}

func checkArtifact(in ArtifactUpsert) (ArtifactUpsert, error) {
	bad := func(f string, a ...any) error { return fmt.Errorf("%w: %s", ErrBadArtifact, fmt.Sprintf(f, a...)) }
	in.ID = ArtifactID(strings.TrimSpace(string(in.ID)))
	if in.ID == "" {
		return in, bad("id is required")
	}
	if !in.Kind.Valid() {
		return in, bad("unknown kind %q", in.Kind)
	}
	if !in.Source.Valid() {
		return in, bad("unknown source %q", in.Source)
	}
	in.Sharer = clip(strings.Join(strings.Fields(in.Sharer), " "), MaxArtifactSharer)
	in.Title = clip(strings.Join(strings.Fields(in.Title), " "), MaxArtifactTitle)
	in.URL = cleanArtifactURL(in.URL)
	in.Caption = clip(strings.TrimSpace(in.Caption), MaxArtifactCaption)
	in.Note = clip(strings.TrimSpace(in.Note), MaxArtifactNote)
	in.Content = clip(strings.TrimSpace(in.Content), MaxArtifactContent)
	in.UnreadableReason = clip(strings.Join(strings.Fields(in.UnreadableReason), " "), MaxArtifactReason)
	in.ShareID = recordingwire.ArtifactShareID(strings.TrimSpace(string(in.ShareID)))
	in.MessageID = recordingwire.ArtifactMessageID(strings.TrimSpace(string(in.MessageID)))
	in.ResourceKey = recordingwire.ArtifactResourceKey(strings.TrimSpace(string(in.ResourceKey)))
	if len(in.ImageData) > 0 {
		if len(in.ImageData) > MaxArtifactImageBytes {
			return in, bad("image exceeds %d bytes", MaxArtifactImageBytes)
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(in.ImageData))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return in, bad("invalid image data")
		}
		mime := "image/" + format
		if mime != PhotoJPEG && mime != PhotoPNG {
			return in, bad("image mime must be %s or %s", PhotoJPEG, PhotoPNG)
		}
		if max(cfg.Width, cfg.Height) > MaxArtifactImageSide {
			return in, bad("image side exceeds %d pixels", MaxArtifactImageSide)
		}
		if _, _, err := image.Decode(bytes.NewReader(in.ImageData)); err != nil {
			return in, bad("truncated or corrupt image data")
		}
		in.Mime = mime
		in.Width = cfg.Width
		in.Height = cfg.Height
	} else {
		in.Mime, in.Width, in.Height = "", 0, 0
	}
	return in, nil
}

func cleanArtifactURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return clip(u.String(), MaxArtifactURL)
}

// ArtifactRoomCoalesceWindow bounds how frequently repeated content updates to an already-delivered
// shared artifact start a new live meeting room turn (stored content and Version still update at once).
var ArtifactRoomCoalesceWindow = 2 * time.Minute

func sameArtifactURL(a, b string) bool {
	return recordingwire.SameArtifactURL(a, b)
}

func findExistingArtifact(list []storedArtifact, in ArtifactUpsert) int {
	for i, a := range list {
		if a.ID == in.ID {
			return i
		}
	}
	if in.ShareID != "" {
		for i, a := range list {
			if a.ShareID == in.ShareID {
				return i
			}
		}
	}
	if in.URL != "" {
		for i, a := range list {
			if a.URL != "" && sameArtifactURL(a.URL, in.URL) {
				return i
			}
		}
	}
	return -1
}

func (e *engine) artifactUpsert(id string, in ArtifactUpsert, now time.Time) (art Artifact, revMoved, material bool, err error) {
	st := e.Store
	st.recMu.Lock()
	defer st.recMu.Unlock()
	if gone := st.tombstoned(id); gone {
		return Artifact{}, false, false, ErrRecordingDeleted
	}
	r, ok := st.Recording(id)
	if !ok {
		return Artifact{}, false, false, ErrNotFound
	}
	if st.ReadOnly() {
		return Artifact{}, false, false, ErrReadOnly
	}
	if r.Kind != RecordingMeeting {
		return Artifact{}, false, false, ErrNotMeeting
	}
	if r.Trimmed() {
		return Artifact{}, false, false, ErrTranscriptExpired
	}
	b, err := st.readArtifacts(id)
	if err != nil {
		return Artifact{}, false, false, err
	}

	idx := findExistingArtifact(b.Artifacts, in)
	var writeImage []byte
	var target storedArtifact

	if idx >= 0 {
		cur := b.Artifacts[idx]
		prevHadContent := strings.TrimSpace(cur.Content) != "" || cur.HasImage
		changed := false
		// Upgrade link -> doc when magic-share or doc reading identifies the same URL as a document.
		if cur.Kind == recordingwire.ArtifactLink && in.Kind == recordingwire.ArtifactDoc {
			cur.Kind = recordingwire.ArtifactDoc
			changed, material = true, true
		}
		if cur.Source == recordingwire.ArtifactSourceChat && in.Source == recordingwire.ArtifactSourceMagicShare {
			cur.Source = recordingwire.ArtifactSourceMagicShare
			changed = true
		}
		if in.OwnerShared && !cur.OwnerShared {
			cur.OwnerShared = true
			changed = true
		}
		if cur.ShareID == "" && in.ShareID != "" {
			cur.ShareID = in.ShareID
			changed = true
		}
		if cur.MessageID == "" && in.MessageID != "" {
			cur.MessageID = in.MessageID
			changed = true
		}
		if cur.ResourceKey == "" && in.ResourceKey != "" {
			cur.ResourceKey = in.ResourceKey
			changed = true
		}
		if cur.Sharer == "" && in.Sharer != "" {
			cur.Sharer = in.Sharer
			changed, material = true, true
		}
		if cur.Title == "" && in.Title != "" {
			cur.Title = in.Title
			changed, material = true, true
		}
		if cur.URL == "" && in.URL != "" {
			cur.URL = in.URL
			changed, material = true, true
		}
		if cur.Caption == "" && in.Caption != "" {
			cur.Caption = in.Caption
			changed, material = true, true
		}
		if cur.Note == "" && in.Note != "" {
			cur.Note = in.Note
			changed, material = true, true
		}
		if !in.SharedAt.IsZero() {
			sharedAt := in.SharedAt.UTC().Truncate(time.Second)
			if cur.SharedAt.IsZero() || sharedAt.Before(cur.SharedAt.UTC().Truncate(time.Second)) {
				cur.SharedAt = sharedAt
				changed = true
			}
		}
		if !in.EndedAt.IsZero() {
			endedAt := in.EndedAt.UTC().Truncate(time.Second)
			if cur.EndedAt.IsZero() || endedAt.After(cur.EndedAt.UTC().Truncate(time.Second)) {
				cur.EndedAt = endedAt
				changed = true
			}
		}
		if in.Content != "" && in.Content != cur.Content {
			cur.Content = in.Content
			cur.UnreadableReason = ""
			changed, material = true, true
		} else if cur.Content == "" && !cur.HasImage && in.UnreadableReason != "" && cur.UnreadableReason == "" {
			cur.UnreadableReason = in.UnreadableReason
			changed, material = true, true
		}
		if len(in.ImageData) > 0 && !cur.HasImage {
			cur.HasImage = true
			cur.Mime = in.Mime
			cur.Width = in.Width
			cur.Height = in.Height
			if cur.Kind == recordingwire.ArtifactImage {
				cur.UnreadableReason = ""
			}
			writeImage = in.ImageData
			changed, material = true, true
		}
		if !changed {
			return cur.Artifact(st.citedArtifacts(id)), false, false, nil
		}
		if material {
			if cur.Version < 1 {
				cur.Version = 1
			}
			cur.Version++
			cur.RoomQueued = true
			coalesced := cur.RoomSentVersion > 0 && prevHadContent && !cur.LastRoomQueuedAt.IsZero() &&
				ArtifactRoomCoalesceWindow > 0 && now.Sub(cur.LastRoomQueuedAt) < ArtifactRoomCoalesceWindow
			if coalesced {
				cur.RoomNotBefore = cur.LastRoomQueuedAt.Add(ArtifactRoomCoalesceWindow).UTC()
			} else {
				cur.RoomNotBefore = time.Time{}
				cur.LastRoomQueuedAt = now.UTC()
			}
		}
		b.Artifacts[idx] = cur
		b.Rev++
		target = cur
	} else {
		if len(b.Artifacts) >= MaxArtifacts {
			return Artifact{}, false, false, ErrArtifactsFull
		}
		a := storedArtifact{
			N:                b.Next,
			ID:               in.ID,
			Kind:             in.Kind,
			Source:           in.Source,
			At:               photoAt(r, in.At, now),
			Sharer:           in.Sharer,
			ShareID:          in.ShareID,
			MessageID:        in.MessageID,
			ResourceKey:      in.ResourceKey,
			Title:            in.Title,
			URL:              in.URL,
			Content:          in.Content,
			Caption:          in.Caption,
			Note:             in.Note,
			UnreadableReason: in.UnreadableReason,
			AddedAt:          now.UTC().Truncate(time.Second),
			Version:          1,
			RoomQueued:       true,
			LastRoomQueuedAt: now.UTC(),
			OwnerShared:      in.OwnerShared,
		}
		if !in.SharedAt.IsZero() {
			a.SharedAt = in.SharedAt.UTC().Truncate(time.Second)
		}
		if !in.EndedAt.IsZero() {
			a.EndedAt = in.EndedAt.UTC().Truncate(time.Second)
		}
		if len(in.ImageData) > 0 {
			a.HasImage = true
			a.Mime = in.Mime
			a.Width = in.Width
			a.Height = in.Height
			if a.Kind == recordingwire.ArtifactImage {
				a.UnreadableReason = ""
			}
			writeImage = in.ImageData
		}
		if a.Content != "" {
			a.UnreadableReason = ""
		}
		b.Artifacts = append(b.Artifacts, a)
		b.Next++
		b.Rev++
		material = true
		target = a
	}

	zone := st.Zone()
	st.recFilesMu.Lock()
	err = st.putArtifactWithImageLocked(id, target, writeImage, &b, r.StartedAt, zone)
	st.recFilesMu.Unlock()
	if err != nil {
		return Artifact{}, false, false, err
	}
	if material {
		if err := e.photosRemakeMinutes(r); err != nil {
			e.logf("recording %s: minutes after an artifact: %v", id, err)
		}
	}
	return target.Artifact(st.citedArtifacts(id)), true, material, nil
}

func (s *store) putArtifactWithImageLocked(id string, a storedArtifact, imageData []byte, b *artifactBook, start time.Time, zone *time.Location) error {
	if !s.photosHereLocked(id) {
		return ErrNotFound
	}
	if len(imageData) > 0 {
		dir := s.path(KindRecording, id, photosDir)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := s.writeRecordingFile(s.path(KindRecording, id, photosDir, a.FileName()), imageData); err != nil {
			return err
		}
	}
	return s.putArtifactsLocked(id, b, start, zone)
}

func artifactCitedChanged(b artifactBook, before, after map[int]bool) bool {
	for _, a := range b.Artifacts {
		if before[a.N] != after[a.N] {
			return true
		}
	}
	return false
}

// ArtifactsForRoom returns recording rawID's shared artifacts queued for delivery to its live meeting room,
// oldest first, whose latest Version has not yet been delivered.
func (e *engine) ArtifactsForRoom(rawID string) []recordingwire.RoomArtifact {
	id, ok := RecordingID(rawID)
	if !ok {
		return nil
	}
	st := e.Store
	st.recMu.Lock()
	defer st.recMu.Unlock()
	b, err := st.readArtifacts(id)
	if err != nil {
		return nil
	}
	cited := st.citedArtifacts(id)
	var out []recordingwire.RoomArtifact
	for _, a := range b.Artifacts {
		ver := max(a.Version, 1)
		if !a.RoomQueued || a.RoomSentVersion >= ver {
			continue
		}
		var notBefore time.Time
		if ArtifactRoomCoalesceWindow > 0 && !a.RoomNotBefore.IsZero() {
			notBefore = a.RoomNotBefore
			if !a.LastRoomQueuedAt.IsZero() {
				if capAt := a.LastRoomQueuedAt.Add(ArtifactRoomCoalesceWindow).UTC(); capAt.Before(notBefore) {
					notBefore = capAt
				}
			}
		}
		out = append(out, recordingwire.RoomArtifact{
			Artifact:  a.Artifact(cited),
			Version:   ver,
			Updated:   a.RoomSentVersion > 0,
			NotBefore: notBefore,
		})
	}
	return out
}

// ArtifactForwarded records that version of artifact n was delivered to recording rawID's meeting room.
func (e *engine) ArtifactForwarded(rawID string, n, version int) error {
	id, ok := RecordingID(rawID)
	if !ok {
		return ErrNotFound
	}
	st := e.Store
	st.recMu.Lock()
	defer st.recMu.Unlock()
	r, ok := st.Recording(id)
	if !ok {
		return ErrNotFound
	}
	if st.ReadOnly() {
		return ErrReadOnly
	}
	b, err := st.readArtifacts(id)
	if err != nil {
		return err
	}
	idx := b.Index(n)
	if idx < 0 {
		return ErrArtifactNotFound
	}
	a := &b.Artifacts[idx]
	ver := max(a.Version, 1)
	if version < 1 {
		version = ver
	}
	if version > a.RoomSentVersion {
		a.RoomSentVersion = version
	}
	if a.RoomSentVersion >= ver {
		a.RoomQueued = false
		a.RoomNotBefore = time.Time{}
		a.LastRoomQueuedAt = time.Now().UTC()
	}
	zone := st.Zone()
	st.recFilesMu.Lock()
	defer st.recFilesMu.Unlock()
	return st.putArtifactsLocked(id, &b, r.StartedAt, zone)
}
