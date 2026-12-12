package taskapp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/modapi"
)

const maxPersonalTodoMaterialBatch = 50

var personalTodoMaterialURLs = lazyre.New(`https?://[^\s\p{Z}<>"\x60，。；：！？）》」』]+`) // i18n-ignore: punctuation delimiters

// PersonalTodoMaterialsEdit validates a batch of source receipts for the personal checklist store.
func PersonalTodoMaterialsEdit(input []modapi.PersonalTodoMaterialReceipt) (json.RawMessage, error) {
	if len(input) == 0 {
		return nil, nil
	}
	if len(input) > maxPersonalTodoMaterialBatch {
		return nil, modapi.ErrPersonalTodoInvalid
	}
	receipts := make(map[string]modapi.PersonalTodoMaterialReceipt, len(input))
	for _, receipt := range input {
		receipt.URL = strings.TrimSpace(receipt.URL)
		receipt.ReadRevision = strings.TrimSpace(receipt.ReadRevision)
		receipt.DigestID = modapi.PersonalTodoDigestID(strings.TrimSpace(string(receipt.DigestID)))
		urlKey, _ := personalTodoMaterialKey(receipt.URL)
		if urlKey == "" {
			return nil, fmt.Errorf("%w: material_receipts requires a valid HTTP(S) URL", modapi.ErrPersonalTodoInvalid)
		}
		receipt.CanonicalRef = db.NormalizePersonalTodoMaterialReceiptRef(receipt.CanonicalRef, receipt.URL)
		if _, exists := receipts[urlKey]; exists {
			return nil, fmt.Errorf("%w: duplicate material_receipts URL", modapi.ErrPersonalTodoInvalid)
		}
		for _, field := range []string{receipt.CanonicalRef, receipt.ReadRevision, string(receipt.DigestID)} {
			if len(field) > 2048 || strings.ContainsFunc(field, unicode.IsControl) {
				return nil, fmt.Errorf("%w: invalid material receipt metadata", modapi.ErrPersonalTodoInvalid)
			}
		}
		if !receipt.VerifiedAt.IsZero() {
			receipt.VerifiedAt = modapi.PersonalTodoTimeOf(new(receipt.VerifiedAt.Time().UTC()))
		}
		receipts[urlKey] = receipt
	}
	raw, err := json.Marshal(receipts)
	if err != nil {
		return nil, err
	}
	return db.NormalizePersonalTodoMaterialReceipts(raw)
}

// PersonalTodoMaterials projects registered receipts and recognizable links from the source text.
func PersonalTodoMaterials(title, notes string, stored json.RawMessage) ([]modapi.PersonalTodoMaterialReceipt, error) {
	receipts := make(map[string]modapi.PersonalTodoMaterialReceipt)
	registeredURLs := make(map[string]bool)
	if len(stored) > 0 {
		normalized, err := db.NormalizePersonalTodoMaterialReceipts(stored)
		if err != nil {
			return nil, err
		}
		var originals map[string]struct {
			modapi.PersonalTodoMaterialReceipt
			URLAliases []string `json:"url_aliases"`
		}
		if err := json.Unmarshal(normalized, &originals); err != nil {
			return nil, err
		}
		for key, receipt := range originals {
			receipts[key] = receipt.PersonalTodoMaterialReceipt
			for _, link := range append(receipt.URLAliases, receipt.URL) {
				urlKey, _ := personalTodoMaterialKey(link)
				registeredURLs[urlKey] = true
			}
		}
	}
	for _, text := range []string{title, notes} {
		for _, raw := range personalTodoMaterialURLs.FindAllString(text, -1) {
			link := trimPersonalTodoMaterialURL(raw)
			key, recognized := personalTodoMaterialKey(link)
			if _, exists := receipts[key]; recognized && !exists && !registeredURLs[key] {
				receipts[key] = modapi.PersonalTodoMaterialReceipt{URL: link, CanonicalRef: key}
			}
		}
	}
	var out []modapi.PersonalTodoMaterialReceipt
	for _, key := range slices.Sorted(maps.Keys(receipts)) {
		out = append(out, receipts[key])
	}
	return out, nil
}

func trimPersonalTodoMaterialURL(raw string) string {
	raw = strings.TrimRight(raw, ".,;:!?]}'")
	excess := strings.Count(raw, ")") - strings.Count(raw, "(")
	for excess > 0 && strings.HasSuffix(raw, ")") {
		raw = strings.TrimSuffix(raw, ")")
		excess--
	}
	return raw
}

func personalTodoMaterialKey(raw string) (key string, recognized bool) {
	if len(raw) > 2048 || strings.ContainsFunc(raw, unicode.IsSpace) {
		return "", false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User != nil || parsed.Hostname() == "" || parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", false
	}
	normalized := db.NormalizePersonalTodoMaterialRef(raw)
	if _, kind, ok := NormalizeTaskLinkURL(raw); ok && (kind == "pull_request" || kind == "issue") {
		return normalized, true
	}
	return normalized, db.PersonalTodoLarkMaterial(parsed)
}

func personalTodoLinkMaterials(link *db.TaskLinkRow, receipts []modapi.PersonalTodoMaterialReceipt) (bool, error) {
	var meta map[string]json.RawMessage
	if len(link.MetaJSON) > 0 {
		if err := json.Unmarshal(link.MetaJSON, &meta); err != nil {
			return false, err
		}
	}
	const field = "material_receipts"
	previous := meta[field]
	if len(receipts) == 0 {
		if len(previous) == 0 {
			return false, nil
		}
		delete(meta, field)
	} else {
		next, err := json.Marshal(receipts)
		if err != nil {
			return false, err
		}
		var oldReceipts []modapi.PersonalTodoMaterialReceipt
		if len(previous) != 0 {
			if err := json.Unmarshal(previous, &oldReceipts); err != nil {
				return false, err
			}
			old, err := json.Marshal(oldReceipts)
			if err != nil {
				return false, err
			}
			if bytes.Equal(old, next) {
				return false, nil
			}
		}
		if meta == nil {
			meta = make(map[string]json.RawMessage)
		}
		meta[field] = next
	}
	raw, err := json.Marshal(meta)
	link.MetaJSON = raw
	return true, err
}
