package app

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"

	"aurelia/internal/jellyfin"
	"aurelia/internal/spotify"
	"aurelia/internal/spotplay"
	"aurelia/internal/theme"
)

// Repeat modes.
const (
	repeatOff = iota
	repeatAll
	repeatOne
)

// Settings are what the app keeps between runs, in settings.json of its
// data directory.
type Settings struct {
	// Accounts are the accounts signed in to, of servers and of Spotify
	// (accounts.go).
	Accounts []Account `json:"accounts,omitempty"`
	// Session and Spotify are the one account of older versions, moved
	// into Accounts as the settings are read.
	Session *jellyfin.Session `json:"session,omitempty"`
	Spotify *spotify.Session  `json:"spotify,omitempty"`
	// SpotifyClientID is the app of the user's own that Spotify was
	// signed in to through, kept for signing in again.
	SpotifyClientID string `json:"spotifyClientId,omitempty"`
	// SpotifyHere has Aurelia play Spotify's songs itself, signed in to
	// Spotify as a player with SpotifyPlayer (spotify_here.go).
	SpotifyHere   bool                  `json:"spotifyHere,omitempty"`
	SpotifyPlayer *spotplay.Credentials `json:"spotifyPlayer,omitempty"`
	// SoloistKey and SoloistPaired tell that Spotify's own player, which
	// plays them otherwise (soloist.go), was given the user's key, and is
	// signed in to.
	SoloistKey    bool   `json:"soloistKey,omitempty"`
	SoloistPaired bool   `json:"soloistPaired,omitempty"`
	DeviceID      string `json:"deviceId"`
	// Theme is the ID of a theme, or "auto" for Aurelia's own, light or
	// dark as the system is.
	Theme     string  `json:"theme"`
	Volume    float64 `json:"volume"`
	Muted     bool    `json:"muted,omitempty"`
	Normalize bool    `json:"normalize"`
	// Level is how loud normalized songs play: "loud", "normal" or
	// "quiet".
	Level   string `json:"level,omitempty"`
	Shuffle bool   `json:"shuffle,omitempty"`
	Repeat  int    `json:"repeat,omitempty"`
	// MaxBitrate, in kbit/s, makes the server transcode above it; 0
	// plays files as they are.
	MaxBitrate int `json:"maxBitrate,omitempty"`
	// AudioCacheMB is the room the songs played lately may take on disk,
	// and PictureCacheMB the pictures.
	AudioCacheMB   int `json:"audioCacheMB"`
	PictureCacheMB int `json:"pictureCacheMB"`
	// Proxy is the address of a proxy to reach the network through, as
	// socks5://host:1080, for networks that block the server; "" is none.
	Proxy string `json:"proxy,omitempty"`
	// AutoUpdate installs new versions as they are released.
	AutoUpdate bool   `json:"autoUpdate"`
	AlbumSort  string `json:"albumSort,omitempty"`
	SongSort   string `json:"songSort,omitempty"`
	ArtistSort string `json:"artistSort,omitempty"`
	QueueOpen  bool   `json:"queueOpen,omitempty"`
	// FavoriteSort orders the songs of Favorites: the server does not
	// tell when a song was liked, so the order is the user's to choose.
	FavoriteSort string `json:"favoriteSort,omitempty"`
	// HiddenRecent is the albums taken out of "Jump back in", with when:
	// one played since shows again.
	HiddenRecent map[string]int64 `json:"hiddenRecent,omitempty"`
	// SidebarHidden puts the sidebar away, and SidebarW is its width when
	// the user gave it one.
	SidebarHidden bool `json:"sidebarHidden,omitempty"`
	SidebarW      int  `json:"sidebarW,omitempty"`
	// MiniPinned keeps the small window of the record above the others.
	MiniPinned bool `json:"miniPinned,omitempty"`
	// Tray shows an icon in the menu bar or the tray, and Notify a
	// notification as the song changes while the window is not in front.
	Tray   bool `json:"tray,omitempty"`
	Notify bool `json:"notify,omitempty"`
	// TrayIcon is what the icon shows: "" Aurelia's icon, "art" the
	// cover of the song playing. TrayColor is the color of Aurelia's
	// icon ("" the system's own, or one of trayColors), and TrayText what
	// shows beside it: "" nothing, "song" the song, "artist" the song
	// and the artist (macOS and Linux).
	TrayIcon  string `json:"trayIcon,omitempty"`
	TrayColor string `json:"trayColor,omitempty"`
	TrayText  string `json:"trayText,omitempty"`
	// Scrobble sends plays to ListenBrainz, or to the server at
	// ListenBrainzURL that speaks as it does, with the user's token.
	Scrobble          bool   `json:"scrobble,omitempty"`
	ListenBrainzToken string `json:"lbToken,omitempty"`
	ListenBrainzURL   string `json:"lbURL,omitempty"`
	// Lrclib looks up lyrics the server lacks on LRCLIB (at LrclibURL
	// when set), which is told the song's artist, title, album and length.
	Lrclib    bool   `json:"lrclib,omitempty"`
	LrclibURL string `json:"lrclibURL,omitempty"`
	// Pinned are the albums, artists and playlists kept in the sidebar.
	Pinned []Pin `json:"pinned,omitempty"`
	// CrossfadeSecs is how long the end of a song and the start of the next
	// are heard together; 0 for none.
	CrossfadeSecs int `json:"crossfade,omitempty"`
	// Autoplay goes on with songs like the last when the queue ends.
	Autoplay bool `json:"autoplay,omitempty"`
	// Motion is "" to follow the system's Reduce motion, "on" or "reduced".
	Motion string `json:"motion,omitempty"`
	// OutputDevice is the ID of the output to play on, "" for the
	// system's default, and OutputName what it was called, for when it is
	// not plugged in.
	OutputDevice string `json:"outputDevice,omitempty"`
	OutputName   string `json:"outputName,omitempty"`
	// EQ is the equalizer, and EQPresets the presets the user saved.
	EQ        EQSettings `json:"eq"`
	EQPresets []EQPreset `json:"eqPresets,omitempty"`
	// Mono plays both channels as one; Balance goes from -1, the left
	// channel alone, to 1, the right.
	Mono    bool    `json:"mono,omitempty"`
	Balance float64 `json:"balance,omitempty"`
	// Spatial is spatial audio for headphones: "" off, "auto" while
	// playing on headphones, "on" always.
	Spatial string `json:"spatial,omitempty"`
	// Vinyl plays the music as from a record of its album's. VinylGrade
	// is the record's condition: "" what the album's year makes it, or
	// one of vinylChoices; VinylMore moves it from -1, much cleaner, to 1,
	// much more worn.
	Vinyl      bool    `json:"vinyl,omitempty"`
	VinylGrade string  `json:"vinylGrade,omitempty"`
	VinylMore  float64 `json:"vinylMore,omitempty"`
	// OthersPlaylists shows the playlists other people of the server
	// made public, among the user's own.
	OthersPlaylists bool `json:"othersPlaylists,omitempty"`
	// Jam turns on Jams, in beta: listening together on one network.
	// JamLocked keeps the guests of the user's Jams to adding songs, and
	// JamHidden keeps them from showing to those nearby, who then need
	// the code.
	Jam       bool `json:"jam,omitempty"`
	JamLocked bool `json:"jamLocked,omitempty"`
	JamHidden bool `json:"jamHidden,omitempty"`
	// JamRelay is the user's own Jam relay (relay/ in Aurelia's source),
	// as https://relay.example, and JamRelayKey its key, "" for one open
	// to all: the user's Jams are reached through it from any network,
	// and codes not found on this one are looked for there. Without one,
	// Aurelia's public relay is, unless JamPublicRelayOff.
	JamRelay          string `json:"jamRelay,omitempty"`
	JamRelayKey       string `json:"jamRelayKey,omitempty"`
	JamPublicRelayOff bool   `json:"jamPublicRelayOff,omitempty"`
	// TailnetInvitesOff keeps the devices of the user's tailnet from
	// seeing that Aurelia is open here and inviting the user to Jams,
	// which they may, the beta on or not, unless it is set.
	// TailnetSeen are the devices of the tailnet that were found running
	// Aurelia, by Tailscale's ID of them: they are listed while Aurelia
	// is closed there, to be sent an invite link.
	TailnetInvitesOff bool     `json:"tailnetInvitesOff,omitempty"`
	TailnetSeen       []string `json:"tailnetSeen,omitempty"`
}

// The caches are small by default: the pictures of a library, and the
// songs of an evening. What is to stay is downloaded instead.
const (
	defaultAudioCacheMB   = 300
	defaultPictureCacheMB = 150
)

func defaultSettings() Settings {
	return Settings{Theme: "auto", Volume: 0.8, AudioCacheMB: defaultAudioCacheMB, PictureCacheMB: defaultPictureCacheMB, AutoUpdate: true}
}

// dirs are where the app keeps things.
type dirs struct {
	data  string // settings, themes, the library
	cache string // pictures and songs, which come again
}

// appDirs returns the app's directories; AURELIA_DIR names another place
// for both, as tests and development do.
func appDirs() dirs {
	if d := os.Getenv("AURELIA_DIR"); d != "" {
		return dirs{data: d, cache: filepath.Join(d, "cache")}
	}
	var d dirs
	var err error
	if d.data, err = mygo.App.Path(mygo.PathUserData); err != nil {
		home, _ := os.UserHomeDir()
		d.data = filepath.Join(home, ".aurelia")
	}
	if d.cache, err = mygo.App.Path(mygo.PathCache); err != nil {
		d.cache = filepath.Join(d.data, "cache")
	}
	return d
}

func (d dirs) settingsFile() string { return filepath.Join(d.data, "settings.json") }
func (d dirs) queueFile() string    { return filepath.Join(d.data, "queue.json") }
func (d dirs) themes() string       { return filepath.Join(d.data, "themes") }
func (d dirs) images() string       { return filepath.Join(d.cache, "images") }
func (d dirs) audio() string        { return filepath.Join(d.cache, "audio") }

// downloads is where the songs downloaded for offline are, with their
// pictures: with the app's data, which the system does not clear as it
// may a cache.
func (d dirs) downloads() string { return filepath.Join(d.data, "downloads") }

// libraryFile is where the library of an account is kept, by its key.
func (d dirs) libraryFile(account string) string {
	return filepath.Join(d.data, "library-"+account+".json.gz")
}

func loadSettings(d dirs) Settings {
	s := defaultSettings()
	if err := readKept(d.settingsFile(), &s); err != nil && !errors.Is(err, fs.ErrNotExist) {
		log.Print("the settings: ", err)
	}
	if s.DeviceID == "" {
		var b [12]byte
		rand.Read(b[:])
		s.DeviceID = "aurelia-" + hex.EncodeToString(b[:])
	}
	if s.Theme == "" {
		s.Theme = "auto"
	}
	// Whoever chose Aurelia's own theme when it was lavender keeps it.
	s.Theme = theme.Migrate(s.Theme)
	if s.AudioCacheMB <= 0 {
		s.AudioCacheMB = defaultAudioCacheMB
	}
	if s.PictureCacheMB <= 0 {
		s.PictureCacheMB = defaultPictureCacheMB
	}
	s.Volume = max(0, min(1, s.Volume))
	s.migrateAccounts()
	return s
}

// save writes the settings, which hold the session's token: for the user
// alone to read.
func (s *Settings) save(d dirs) error {
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	return writeKept(d.settingsFile(), b, 0o600)
}

// savedQueue is the queue as it is kept between runs: the songs by their
// IDs, which one played, and where it was; how many after it were added,
// the first PlayNexts of them by Play Next, and while shuffled the order
// of the others without shuffling. Queues kept before those were have
// none of them.
type savedQueue struct {
	Server     string   `json:"server"`
	Songs      []string `json:"songs"`
	Index      int      `json:"index"`
	Position   float64  `json:"position"` // seconds
	Added      int      `json:"added,omitempty"`
	PlayNexts  int      `json:"playNexts,omitempty"`
	Unshuffled []string `json:"unshuffled,omitempty"`
}

// levels are how loud normalized songs play, as Spotify has them: the
// loudness each aims at, and what that adds to the gain the server
// measured, which aims at -18 LUFS.
var levels = []struct {
	id, name string
	db       float64
}{
	{"loud", "Louder", 7},    // -11 LUFS
	{"normal", "Normal", 4},  // -14 LUFS
	{"quiet", "Quieter", -1}, // -19 LUFS
}

// levelDB is what the level of the settings adds to a song's gain.
func (s *Settings) levelDB() float64 {
	for _, l := range levels {
		if l.id == s.Level {
			return l.db
		}
	}
	return 4
}

// Pin is an album, an artist or a playlist kept in the sidebar. Name is
// what it was called, for as long as the library does not say.
type Pin struct {
	Kind string `json:"kind"` // "album", "artist" or "playlist"
	ID   string `json:"id"`
	Name string `json:"name"`
}
