package dashboard

import (
	"net/http"
	"net/url"
	"strings"

	"hanami/internal/drive"
)

// customizeHref builds the Customize-folder link, empty (hiding the menu item) unless
// the drive is on (styling lives in the folder node) and the user can write.
func customizeHref(driveOn, canWrite bool, id, back string) string {
	if !driveOn || !canWrite {
		return ""
	}
	return "/folder/customize?id=" + url.QueryEscape(id) + "&back=" + url.QueryEscape(back)
}

// folderColorList is the ordered, closed set of Finder-style tag-color presets for
// folders (theme-aware via CSS). "" (none) is always allowed too.
var folderColorList = []string{"red", "orange", "yellow", "green", "blue", "purple", "gray"}

func validFolderColor(c string) bool {
	if c == "" {
		return true
	}
	for _, x := range folderColorList {
		if x == c {
			return true
		}
	}
	return false
}

// curatedEmojis are the click-to-pick folder icons in the Customize modal; the free
// input covers anything else.
var curatedEmojis = []string{"📁", "🎵", "🎬", "🖼️", "📷", "📚", "💼", "💻", "📄", "⭐", "🎮", "📦", "🔒", "🎨", "❤️", "🚀"}

// clampEmoji bounds a folder emoji to one short glyph: non-empty, non-ASCII (so a
// plain letter/digit or markup can't stand in), a few runes at most (ZWJ/skin-tone
// sequences), and no whitespace. Anything else clears it.
func clampEmoji(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return ""
	}
	runes := []rune(s)
	if len(runes) > 8 || runes[0] < 128 {
		return ""
	}
	return s
}

type customizeFolderData struct {
	ID          string
	Name        string
	Color       string
	Emoji       string // the folder's current emoji (for matching a curated radio)
	CustomEmoji string // set only when the current emoji isn't in the curated set, so the free input shows it
	Colors      []string
	Emojis      []string
	Back        string
}

func curatedEmoji(e string) bool {
	for _, x := range curatedEmojis {
		if x == e {
			return true
		}
	}
	return false
}

// CustomizeFolder renders the color + emoji picker for a folder (drive folders only).
func (d *Dashboard) CustomizeFolder(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "customize folders")
	if !ok {
		return
	}
	id := r.URL.Query().Get("id")
	folderList, _, _ := d.cachedView(r.Context(), sess)
	f := folderByID(folderList, id)
	if f == nil {
		d.blankModal(w)
		return
	}
	custom := ""
	if f.Emoji != "" && !curatedEmoji(f.Emoji) {
		custom = f.Emoji
	}
	w.Header().Set("content-type", "text/html; charset=utf-8")
	_ = d.customizeFolderModal.Execute(w, customizeFolderData{
		ID: id, Name: f.Name, Color: f.Color, Emoji: f.Emoji, CustomEmoji: custom,
		Colors: folderColorList, Emojis: curatedEmojis, Back: backOf(r),
	})
}

// SetFolderStyle applies a folder's tag color and custom emoji by editing its drive
// node. Drive-only: folder styling lives in the node, so legacy folders have no place
// to store it (the menu entry is hidden there anyway).
func (d *Dashboard) SetFolderStyle(w http.ResponseWriter, r *http.Request) {
	sess, ok := d.requireSigner(w, r, "customize folders")
	if !ok {
		return
	}
	if d.refuseWhenImporting(w, sess) {
		return
	}
	id := r.PostFormValue("id")
	color := r.PostFormValue("color")
	if !validFolderColor(color) {
		color = ""
	}
	// A free-text emoji wins over the curated radio, so typing one overrides a pick.
	emoji := r.PostFormValue("emoji_custom")
	if strings.TrimSpace(emoji) == "" {
		emoji = r.PostFormValue("emoji")
	}
	emoji = clampEmoji(emoji)

	ctx := r.Context()
	if d.hasDrive(ctx, sess) {
		if tree, ok := d.loadDriveTree(ctx, sess); ok {
			if node, exists := tree.Get(id); exists && node.Type == drive.TypeFolder {
				node.Color, node.Emoji = color, emoji
				if err := d.putNode(ctx, sess, id, node); err != nil {
					opError(w, "Couldn't update the folder: "+err.Error())
					return
				}
			}
		}
		d.invalidateCacheFor(sess.Pubkey)
	}
	redirectHelm(w, backOf(r))
}
