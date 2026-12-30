# To do

What is wanted for Aurelia, and what of it is done.

## How this list is kept

Claude keeps this file up to date, every time, without being asked:

- An item moves to [Done](#done) only once it is built **and** verified
  working as it was asked for: run in the app, not only compiled or
  tested in parts. Until then it stays here.
- When it moves, it takes the date, the version or commit it went into,
  and a line on how it was verified.
- An item done in part stays here, with its finished parts ticked.
- Anything new that is asked for is added here first.
- The file is updated in the same change as the work, not later.

Every item holds to what Aurelia already promises: about 100 MB of
memory, 120 frames a second, no webview, pages that show at once, and
little kept on disk.

## To do

### From the design critique (2026-11-09, 27/40)

Built, with tests and screenshots checked; not yet seen running in the
app, so each stays here until it is.

- [ ] Search's "/" and Cmd+K put the keyboard in the field's text; Up
      from the top result goes back to it.
- [ ] Downloaded is one quiet check, in rows and the header; colour only
      while a download goes on; a failed one says so.
- [ ] One meaning per icon: Lyrics a quote, Now Playing its own, Browse
      in colour; Favorites says Play and Shuffle.
- [ ] The player bar's right side: Now Playing, Queue, "…" (sleep timer,
      the device to play on), volume.
- [ ] A small window keeps the album's buttons on one line, the song's
      name whole, and Shuffle in reach.
- [ ] Sea glass themes by default, and the app's icon in sea glass; the
      lavender kept as Lavender.

### Playing like Spotify

Built in 0.4.0, with tests for each; not yet seen running in the app,
so each stays here until it is.

- [ ] Play plays in order, only Shuffle shuffles; a song from search
      plays, then music like it.
- [ ] Songs added play next, under "Next in queue"; shuffling keeps them
      and the order moved by hand; the order kept over a restart; Clear
      undone.
- [ ] The music goes on past a song that will not load; Play after it
      stopped plays on; Next in a crossfade goes on with the song coming
      in; a seek back is not scrobbled again; the queue of another
      device offers no edits it would ignore.
- [ ] Several songs chosen, with their menu; dragged to a playlist, the
      queue, or another place in a playlist.
- [ ] Search's top result, Enter and Down.
- [ ] Playlists: others' not taken for yours, names told apart, menus,
      the picker, asking before adding twice, undoing a removal.
- [ ] The playing row's pause, Favorites' Play and order, the heart's
      toast, Remove all asking, Show all keeping the order, places kept.

### Jams, in beta (asked 2026-11-23)

Listening together on one network, as Spotify's Jams: the host's queue
is everyone's, each plays it on their own computer with their own sound
settings, and songs a guest's server lacks play from whoever has them,
as a DS game is played from one copy. Built, with tests
(`internal/jam`, `internal/app/jam_test.go`); run in the app on Linux, three
copies at once under Xvfb against two stand-in Jellyfin servers, with the
real sound engine on PipeWire's null sink. What was seen there is ticked.

- [x] Settings ▸ Beta turns Jams on; the player's bar then has a Jam
      button, and its "…" a Jam item.
- [x] Start a Jam: a code, the people in it, guests' control and being
      shown nearby, End Jam; the strip above the player's bar.
- [x] Join with the code alone (the host found by broadcast), with an
      invite (its address), or from the Jams found nearby, which asks the
      host: "Let in" from its toast or its dialog.
- [x] Everyone plays the host's song, within 20 ms of it once the
      device's buffer is allowed for, and stays there across the end of a
      song, with crossfade and vinyl on for one guest and not the others.
- [x] A guest's add, pause and seek reach everyone; without control a
      guest's skip and removal are refused, and the queue says so.
- [x] Songs of another server: the host's played by a guest of another
      server through the host; a guest's played by the host and a third
      guest through the host, from the guest, which its server sent once;
      covers the same way.
- [x] Someone not signed in joins from the sign-in page, and hears and
      sees everything through the host.
- [x] A host gone for 30 s (its process stopped): the guests play on,
      say "reconnecting…", and come back in by themselves.
- [x] Leaving brings the guest's own queue back; ending tells the guests,
      and takes the guests' songs out of the host's queue.
- [ ] Seen working on macOS (the Local Network permission, asked once)
      and on Windows (its firewall's question), and between two real
      computers on Wi-Fi.
- [ ] Lyrics of a song of another server, through the Jam: built and
      tested (`TestJamAcrossServers`), not yet seen in the app with a
      server that has lyrics.

### Jams over Tailscale, in beta (asked 2026-11-23)

The Jam's dialog lists the devices of the tailnet that run Aurelia, to
invite or join; invites reach devices whose Jams are off; who is who is
Tailscale's WhoIs. Built on Jams (`internal/tailnet`, `internal/jam`'s
door, `internal/app/tailnet.go`), with tests against a fake of Tailscale
(`internal/tailnet`, `internal/jam/door_test.go`, `internal/app/tailnet_test.go`).
The client library adds about 1.3 MB to the app (pinned at v1.102.5,
which needs no newer Go). Run in the app on Linux against this computer's
real Tailscale (1.104.5): what was seen there is ticked.

- [x] Tailscale read without root: the tailnet's devices, whose each is
      (yours, someone else's, tagged), the people shared with; its
      changes watched (a daemon of 1.104 turns away NotifyRateLimit: the
      watch does without).
- [x] The listener opens on the Tailscale addresses alone (100.x and
      fd7a:…, port 47475): it answers there, with WhoIs of the caller,
      and not on the LAN address nor on 127.0.0.1.
- [x] A Jam held here goes through it: its own listener falls back to
      another port on Linux, and the tailnet invite link names the
      Tailscale address at 47475.
- [x] A device of the same Tailscale user joins without the code and
      without asking, by WhoIs, and plays the host's songs through it.
- [x] Two real devices, 0.8.0 (2026-11-27): a MacBook hosting, its
      door answering over Tailscale (through a DERP relay); this Linux
      computer, the same user's, joining without the code; a shared-with
      person on Linux in the Jam too.
- [x] In step over a slow link: guests were a steady 0.5-1.1 s behind
      (5 s for the shared-with person), as a song moved to was heard late
      by the time it took to load, and only 2.5 s was corrected. Guests
      now learn that time and move back in step past 300 ms: within
      ±30 ms over the relay, and through a relay of 900 ms each way.
- [x] Pause and play in step (asked 2026-11-27): a guest paused late,
      as the word came, and stayed off. Measured through a relay of one
      queue for every connection (`slowlink`, as Tailscale's DERP is):
      guests pause at the host's very place and play on within ~5 ms of
      it; a link 2.4 times the song's bit rate, cold, is in step after
      ~15 s and then within ±50 ms, the host's word taking the link's
      latency (0.15 s) and not 2.3 s, now that songs come only 30 s ahead.
- [ ] A guest's laptop going to sleep paused the Jam for everyone
      (asked 2026-11-27): Linux desktops pause players through MPRIS as
      the computer sleeps, which a guest asked of the host. Pauses from
      outside the window now pause the guest alone, and one as it slept
      catches up as it wakes (tests); on Linux the desktop's portal is
      asked not to suspend while music plays. Not tried: a real sleep, and
      the portal on a desktop (this computer has no desktop session; the
      call is given up after 10 s).
- [x] The Jam's activity, who did what (asked 2026-11-27): in the
      dialog, the latest first, and toasts of what others did to what
      plays; tested, and seen in the dialog (headless frames).
- [ ] Jams through a relay of the user's own (asked 2026-11-27): relay/,
      its own module (yamux over one upgraded connection from the host;
      guests at /r/<room>/; codes looked up, slowed). Tested: the relay's
      own tests; the app's host and guest through a stand-in relay; and
      live on this computer, the real relay with two instances: an
      invite whose network address answers is joined there, one whose
      address does not (another network) through the relay, in step
      within ±15 ms, songs from the host through it; a wrong key and a
      relay not there shown on the host. ~9 MB of memory carrying a Jam.
      Not tried: on the user's VPS behind HTTPS (Caddy or nginx), and
      two real devices on different networks.
- [ ] Two real devices still: Invite to a device whose Jams are off and
      "Turn on and join", Join from the list, Copy invite link for a
      device with Aurelia closed, someone else's device asking as who
      they are. Only the tests do these yet.
- [ ] An invite from a shared-with person's device, which can't be
      reached from here, offers to host instead of failing to join: only
      the tests do it yet.
- [ ] macOS: one of the two Tailscale apps works (the MacBook's; which,
      not known); the other, and whether its firewall asks.
- [ ] Windows: the named pipe, and the firewall's question as the
      listener opens.

### Spotify in Aurelia and in Jams (asked 2026-12-30)

"Support Spotify playback in Jams; a necessary feature, even if only for
Premium." Spotify stopped giving most accounts the songs the way 0.12.0
played them (go-librespot: "failed retrieving aes key with code 1", seen
with a real account on 2026-12-30), so Spotify's own player for other
programs, Soloist, makes the sound, and Aurelia's engine keeps the time in
silence (`internal/soloist`, `internal/app/soloist.go`). Tested against a
stand-in, and on Linux against Soloist 2.1.1 and a real Premium account on
2026-12-30 (`soloist_live_test.go`), by the app's own code but not from its
window: ticked below as seen there.

- [x] Soloist taken in from Spotify's download, given the key, and signed
      in by choosing Aurelia in Spotify's app.
- [x] Spotify's songs play, pause, move and follow each other: a song
      begins in about half a second, 13 times out of 13.
- [x] In a Jam, a host's Spotify songs on a guest's own account, in step
      through a move and a skip: the real Soloist as the host's, then as
      the guest's, with a stand-in for the other; within 140 ms in 9 runs.
- [ ] The same from the window, with the sound heard; the settings' steps
      clicked through.
- [ ] A Jam of two real Premium accounts.
- [ ] macOS and Windows: Soloist started, ended, and its window hidden.
- [ ] No gap between two songs of Spotify's: Soloist's queue takes songs
      but lets none be taken out, so each is started as the last ends.

### The review of 2026-12-30

Three readings of the code: the app; the sound and the services; Jams.
Fixed, each with a test that fails on the old code, not yet seen in the
app:

- [ ] A guest could end the host's app, asking for a place outside the
      queue; a stranger could have it take memory without end.
- [ ] Through the relay, guests got no songs nor pictures from the host.
- [ ] The relay knew the code, and so could let itself in: an invite now
      carries a secret the relay is not told, and through the relay the
      code alone asks the host.
- [ ] A move in the last second and a half of a song moved the next one.
- [ ] Moving Spotify's songs to another device left them playing here too
      (no test of its own).

Fixed for 0.13.0 (asked 2026-12-30), each with a test that fails without
it, and seen that day in the app on Linux, under Xvfb with a stand-in
Jellyfin server and a PulseAudio of the test's own, but for what is said:

- [x] A damaged `downloads.json` deleted every download, and a damaged
      `settings.json` was replaced by the defaults: both have a copy that is
      read then, the damaged one is set aside, and songs no list names
      stay and are listed again from the library. Seen: the app opened
      still signed in with its settings cut short. The downloads: the test
      alone.
- [x] A damaged Ogg file, or a move past the real end of an MP3, ended the
      app (the tests alone: 176 damaged files).
- [x] With the window closed to the tray, the app stopped hearing its
      engine: the music ended after the next song, and the tray's Show
      Aurelia did nothing. Seen: four songs in a row with the window
      closed, and the window back. Not on Windows.
- [x] After the sound server restarted there was no sound until the app
      did. Seen: PulseAudio killed in the middle of a song, which went on
      once it was back.
- [x] A connection cut in the middle of a song passed for its end: the
      rest is asked for from where it was cut, for half a minute, and then
      the song fails and says so. Seen: a song cut in half played whole.

Found, and not fixed yet; what loses something or ends the app first:

- [ ] Signing out of an account whose songs are "Next in queue" can end
      the app; the saved queue is lost if it was never restored.
- [ ] A wrong answer with status 200 is kept as the song for good.
- [ ] A FLAC with something after its last frame ends the album after three
      songs.
- [ ] A page that fails to load is asked for again in every frame.
- [ ] The next song on a slow server silences the one playing.
- [ ] A Jam: the code goes in clear on the local network, and can be
      guessed without limit; a guest removed can come back; a laptop asleep
      for 90 seconds is dropped; the queue has no limit.
- [ ] The public relay can be run out of memory by strangers.
- [ ] A Jam's guest on Linux freezes when the desktop sets the loop mode.
- [ ] MP3s have a gap between them, which the README says they do not.
- [ ] One listen ListenBrainz refuses keeps back all after it.
- [ ] Signing in fails when the server's address redirects.

### Found on the way

- [x] Playing Spotify in Aurelia ended the app as it connected, in 0.12.0
      (found 2026-12-30): go-librespot's `NewHttpClient` takes
      `http.DefaultTransport` for an `*http.Transport`, which Aurelia
      replaces with its own (`internal/network`), and the panic is on a
      goroutine nothing recovers. Fixed with a client of Aurelia's own
      transport; seen signing in with a real account that day, by a test.
- [ ] Search's shortcuts ("/" and Cmd+K) focus the field's box, not its
      text, so typing goes nowhere: `ui.SearchField`'s `Focus` in mygo.
- [ ] A FLAC of more than two channels plays only its front left and
      right (`flacDecoder.Read` reads subframes 0 and 1): mix it down.
- [ ] Spatial audio on macOS through Apple's own renderer (personalized,
      head tracked, set in Control Center): output by
      AVSampleBufferAudioRenderer, which spatializes stereo, or the
      SpatialMixer audio unit; both found working on this Mac from Go.
      Dolby Atmos itself needs Dolby's licence and is not planned.

### Quick animations across the app

- [ ] Short, light animations so that the app does not feel bland, none
      of which makes anything wait: a page still shows at once.
  - [ ] Pressing and hovering: buttons, rows, cards and covers answer
        with a small movement, not only a change of color. *(the play
        button of a tile now rises in under the pointer; colors already
        fade; no press movement yet)*
  - [x] A page changing has a hint of movement: it comes in 8 points up
        over 150 ms, the page before goes at once. *(measured: no slow
        frame during navigation with it on that was not there with it off)*
  - [ ] The queue, the sidebar and pictures slide, collapse and fade in.
        *(written, and the tests and frame times are clean; not yet seen
        running, as the screen was locked)*
  - [x] The bars of the song playing in a list move with the music, rest
        when it is paused, and are painted twenty times a second only
        while it plays. *(seen in the app: 127 MB and about 5% CPU while
        playing with them on screen)*
  - [ ] The play button turning into pause, the heart when a song is
        liked.
  - [ ] Lists: a song added to, taken from or dragged in the queue moves
        to its place.
  - [x] A setting to turn animations down, following the system's
        "Reduce motion": Settings ▸ Appearance ▸ Animations. *(the desktop's
        wish is read by MyGo for macOS, Windows and GNOME; here it reads
        "off", and the setting's own On and Reduced were tried in the
        app)*
  - [ ] Measured: still 120 frames a second while they run, and no more
        memory at rest. *(no slow frames added; the frame rate itself not
        yet measured)*

### More audio settings

- [ ] Choose the output device, kept between runs as the default.
  - [x] A list of the computer's outputs in Settings ▸ Playback, with
        "System default" first. *(macOS verified)*
  - [x] The choice is kept; if that device is gone when Aurelia opens,
        it plays on the system's default and goes back when it returns.
        *(macOS verified; the return is checked every five seconds)*
  - [x] Changing the device while a song plays does not stop the song.
        *(macOS verified, to a virtual device and back)*
  - [ ] On macOS, Windows and Linux. **macOS** verified in the app.
        **Linux, PulseAudio** verified in CI (`TestPulseDevices`): sound
        was played on one of two sinks, moved to the other while it played,
        and PulseAudio was asked which it was on; a sink that does not
        exist falls back to the default. **Linux, ALSA** is written (its
        outputs are listed from ALSA's hints and one is opened by name) and
        not tried: CI has PulseAudio. **Windows** (WASAPI) is written
        (the endpoints are listed and opened by ID, and the render loop
        opens another when asked) and vetted, and its listing runs in CI,
        where no sound card exists: no one has played through it yet.
- [ ] Vinyl: the music as if from its album's record (asked 2026-11-21).
      Built, with tests in `internal/audio/vinyl_test.go` and
      `internal/app/vinyl_test.go`; not yet heard in the app, so it stays here until
      it is.
  - [x] A groove traced as it is in life, not noise laid over: the music
        cut with the RIAA curve into a 45/45 groove, worn by the old
        stylus (its crests flattened, its fine detail smoothed, grit
        where it was hammered), dust and scratches on it, traced by an
        elliptical tip at twice the rate, played back through the RIAA
        curve. *(tests: the hiss of each grade within 1 dB of its level;
        the treble the wear takes to 0.02 dB of theory; tracing distortion
        of 0.35% and 1.7% at the outer and inner grooves for 1 kHz at
        -6 dBFS; the crackle quieter in mono; a scratch every 1.8 s)*
  - [x] Where a record has it: between songs and in quiet passages, at
        the start of a side (the needle drop and the lead-in) and its end
        (the run-out, a turn of the locked groove, the lift), on the loud
        highs of worn records, more at the end of a side. *(tested on the
        engine: the lead-in a revolution long, songs of a side gapless,
        the other side after the flip)*
  - [x] By the album's year, or a grade of Goldmine's, and a slider for
        cleaner or more worn; 78s for albums before 1950, 45s for a few
        songs. In Settings ▸ Playback and the player's "…".
  - [ ] Heard in the app on a real library, on macOS, Windows and Linux,
        with the grades and the side flips judged by ear.
- [ ] *Suggested, to choose from:*
  - [ ] Normalization by album as well as by song, so that an album
        keeps its own quiet and loud songs.
  - [ ] The output's sample rate following the song's, where the device
        allows, in place of resampling.

### Asked for on 2026-10-10

Chosen by the user from a list of suggestions. Each group is one piece
of work, verified and committed by itself.

Knowing what you play

- [ ] A history of plays kept by Aurelia: the song, when, and how much
      of it was heard. Small on disk, and never sent anywhere.
- [ ] Smart playlists: rules (genre, decade, liked, added lately, not
      played for a time, played often or never, downloaded, lossless)
      that are worked out from the library on disk, at once, and kept up
      to date by themselves.
- [ ] Songs that are really alike, not only of the same genre, with no
      plugin on the server. In layers, each used where it is there:
  - [ ] What the library and the history already say: the same artists,
        genres and years, what is played together, what is skipped.
  - [ ] What other listeners play together, asked of ListenBrainz and
        matched to the library (off unless turned on, as it names songs
        to a service).
  - [ ] How the songs sound: tempo, loudness, brightness and timbre
        measured here as songs pass through the cache and the downloads,
        a few hundred bytes a song. No model to ship, no song fetched
        only to be measured unless asked.
  - [ ] The server's own "instant mix", which is better when the server
        has a plugin for it.
- [ ] Home: "Rediscover" (liked or once played often, not heard for a
      long time) and "Added but never played".
- [ ] A year in review, from the history: it opens at the end of each
      year, for that year.
- [ ] Recommendations from ListenBrainz, those the library has.

Commands and control

- [ ] ⌘K (Ctrl+K on Windows and Linux) runs commands as well as
      searching: sleep in 30 minutes, switch the output, a theme, a page,
      anything a menu or a shortcut does.
- [ ] ⌘Z (Ctrl+Z) undoes a change to the queue: replaced, cleared, a
      song taken out or moved. ⇧⌘Z does it again.
- [ ] What was played before, in the queue.
- [ ] A command line (`aurelia play …`, `aurelia next`, `aurelia status`)
      and `aurelia://` links, so that Raycast, Alfred and scripts can
      drive the app that runs.

Sound

- [ ] Exclusive, bit-perfect output: the device is taken for Aurelia
      alone, at the song's own sample rate and depth, with nothing
      resampled or mixed. With it, the output's sample rate following
      the song's where the device allows.
- [ ] Headphone correction from AutoEq: choose your headphones, and
      their correction is loaded into the equalizer.
- [ ] A waveform as the seek bar, for songs that are cached or
      downloaded.
- [ ] A shuffle that keeps an artist's songs apart and favors what has
      been played less.

Library and discovery

- [ ] New releases from the artists you have, and what a discography is
      missing, from MusicBrainz.
- [ ] Import a playlist from Spotify, Apple Music or an M3U file,
      matched to the library, with a list of what is missing. Export a
      playlist as M3U.
- [ ] Filters on any list: lossless, downloaded, liked.
- [ ] A quality for downloads, apart from the one for streaming.

Accessibility

- [ ] Find what MyGo gives to screen readers (VoiceOver, Narrator, Orca)
      and what it does not, and name every control, list and page as far
      as it allows. Say plainly what cannot be done from here.

Other speakers

- [ ] Cast to Chromecast, UPnP/DLNA and Sonos from "Play on another
      device".
- [ ] Home Assistant: its media players as places to play, and Aurelia
      as something it can see and control.
- [ ] Bluetooth: what more than choosing it as the output is worth
      having (its name and battery, moving to it when it connects).

### Spotify, asked for on 2026-12-02

Spotify with feature parity to Jellyfin, for Premium users who bring a
key (client ID) of their own, and set up as easily as can be. This comes
ahead of the order under [Later](#later-one-player-for-everything), as
it was asked for. Spotify's sound is played by Spotify Connect (its own
app or a speaker), with Aurelia choosing and showing what plays: playing
it inside Aurelia would take an unofficial, GPL library against
Spotify's terms. So the equalizer, crossfade, normalization, the output
device and downloads do not apply to it, and the app hides them.

Everything below is written and passes tests against a fake Spotify
(`internal/spotify/spotifytest`), with vet and the race detector clean.

On 2026-12-02 the parts that speak to Spotify were tried against the
real one, with the user's Premium account and an app of their own, by
tests run by hand (not committed):

- Signing in through the browser, with the code exchanged for tokens.
- Reading the whole library as the app does: about 2.7 seconds and 1 MB
  for a library of a few hundred albums and a couple of thousand songs.
- Saving and removing a song, an album and an artist, each put back
  after.
- A playlist made, added to, reordered, taken from, added to at a
  place, renamed and deleted, in the right order each time.
- Playing on a device at volume 0: from a chosen song, pause, resume,
  seek, next, previous, shuffle, repeat, the queue, and an album from
  its second song.

That found and fixed two things the fake had right and Spotify did not:
an artist's albums come at most 10 at a time, and Spotify does list the
songs of some playlists the user follows. The app itself has not yet
been run with the real account, so nothing moves to Done until it has.

- [ ] Setting up: Jellyfin or Spotify chosen on the first page; for
      Spotify, numbered steps: what is needed, then the dashboard opened
      in the browser, the app's name, description and redirect URI to
      copy, the client ID pasted back (checked), and signing in through
      the browser (PKCE: no client secret). *(each step drawn and
      checked in a test render)*
  - [x] Screenshots for the steps, from the user, blurred and cropped,
        in `assets/spotify-setup/step-1..3.jpg`. *(2026-12-02; seen in
        a test render of the steps)*
- [ ] The library: saved albums, followed artists, liked songs (their
      albums known in part), playlists (own and followed), recently
      played, and top songs and artists for Home and the page of what
      is played most.
- [ ] Pages: album, artist, playlist (a followed playlist shows its
      songs where Spotify lists them, and otherwise plays whole, as
      Spotify's own), search with Spotify's catalogue under the
      library's results.
- [ ] Favorites (hearts save to and remove from Spotify), and playlists
      made, renamed, deleted, added to (asking first about songs in them
      already), taken from (with Undo) and reordered (Move Up and Down,
      and dragging).
- [ ] What Spotify cannot do is hidden: Jams, spatial audio, vinyl, the
      equalizer and the rest of Aurelia's own sound, downloads,
      scrobbling and Start Radio.
- [ ] Playing: on the device chosen, or Spotify's app opened when there
      is none; play, pause, seek, next, previous, shuffle, repeat,
      volume, mute and the queue; what plays elsewhere shown and
      followed.
- [ ] Settings: the account, signing out, and the playback card that
      says why the audio settings do not apply.
- [ ] Tried with a real Premium account, in the app. *(the API calls
      underneath were, on 2026-12-02: see above)*

### More than one account, asked for on 2026-12-02

Several Jellyfin accounts, of one server or many, and Spotify, shown as
one library. Written and tested against fake servers (two accounts of
Jellyfin and Spotify at once, the hand-over of a mixed queue, settings
of 0.10 moving in); not yet tried with real accounts side by side.

- [x] Settings ▸ Accounts: each account with its mark, user, server and
      how its library is; Add Account through the sign-in page; Sign out
      of one, asked first.
- [x] One library: each account's read and kept on its own and merged;
      an item records which accounts have it, and is asked of them.
      Users of one server share its items, so they show once; Jellyfin
      and Spotify copies of a song both show.
- [x] Marks of the service on songs, albums, artists and playlists, with
      Jellyfin and Spotify both signed in to.
- [x] A menu of the accounts on Albums, Artists, Songs and Favorites.
- [x] Hearts, playlists, pictures, lyrics, streams, downloads and the
      server's play reports go to the song's account.
- [x] Mixed queues: Spotify plays its run of songs, Aurelia the rest.
- [ ] Tried with two real servers and Spotify together.
- [ ] Jams with songs of a second server: they play through the host,
      but their pictures and lyrics are not passed on.
- [ ] Orders of other devices are heard from the first server only.

### YouTube Music, looked into on 2026-12-02

Asked: how feasible it would be, through a third-party API such as
ytmusicapi. Not started; for the user to decide.

- The library, search, playlists and likes could be read and written by
  porting what ytmusicapi does to Go (it speaks YouTube Music's private
  web API). It is unofficial and breaks when YouTube changes things.
- Signing in: YouTube's OAuth for it stopped working in August 2025, so
  only the browser's cookies, copied in by the user, are left.
- The sound is not given by that API. It would take yt-dlp (with Deno
  for YouTube's scripts), installed by the user, as Aurelia cannot ship
  it; streams are signed and change.
- It is against YouTube's terms, and accounts used this way risk being
  closed. That goes against how this list has treated unofficial
  playback (see Spotify above), so at most it would be an experiment,
  off unless turned on, with that said plainly.

### Ideas from other players

Taken from Spotify and from other clients of Jellyfin and Navidrome
(Feishin, Finamp, Supersonic, Plexamp). These are Claude's suggestions,
not asked for one by one: strike out what is not wanted.

Library

- [ ] Select several songs (shift and ⌘ click) to queue, download, like
      or add to a playlist together.

Desktop

- [ ] Scrobbling to Last.fm. *(ListenBrainz is done; Last.fm asks each
      user for an API key and secret of their own, which is more to set up
      than it is worth until asked for again)*
- [ ] Discord shows what plays.
- [ ] A visualizer on the record.

Formats

- [ ] Opus, AAC and Ogg Vorbis decoded here, in place of asking the
      server to convert them.

Other servers and services are under [Later](#later-one-player-for-everything).

## Later: one player for everything

Asked for on 2026-10-09 as where Aurelia is to go in time. It is not to
be started before the list above unless asked.

### What is wanted

- [ ] Aurelia plays from any kind of source, chosen when it is set up:
      Jellyfin, music files on the computer, Navidrome, Spotify (through
      its API, with Premium), or anything else.
- [ ] Each of them complete, not a lesser copy of the Jellyfin one:
      library, search, playlists, favorites, lyrics, downloads and the
      rest, as far as the service allows.
- [ ] Several services at once, in one of two ways, as the user
      chooses:
  - [ ] **Together:** all of them mixed into one library, one search and
        one queue.
  - [ ] **Apart:** each service or account in a profile of its own, with
        nothing crossing between them.

### How it might be built

A sketch, to be decided properly when the work starts.

**1. A source, in place of Jellyfin.** Today the pages, the player and
the downloads speak to `internal/jellyfin` directly, and
`internal/library` holds songs under Jellyfin's IDs. An interface goes
between them, which each service implements:

- sign in, and say who is signed in;
- the library: albums, artists, songs, playlists, and what changed
  since last time;
- a song's sound, as a stream the audio engine can read and seek;
- pictures and lyrics;
- favorites, plays reported, playlists changed;
- what it cannot do, so that the app hides what does not apply (no
  downloads, no lyrics, no other devices, sound not given to the app).

Jellyfin is moved behind it first, with nothing changing on screen: that
step is verified alone before any second service is written.

**2. IDs that say where a thing is from.** Every song, album, artist and
playlist carries its source with its ID, so that caches, downloads, the
saved queue and the albums hidden from Home never confuse two services.
What is on disk from before (settings, queue, downloads) is carried over
when the app updates.

**3. Accounts, not one session.** `Settings.Session` becomes a list of
accounts, each with its own index of the library on disk (the index is
already one file per session).

**4. The sources.**

- **Navidrome**, through the Subsonic API with the OpenSubsonic
  additions, which also gives Gonic, Airsonic, Ampache and the like. It
  is close to Jellyfin in shape, so it is the one to write second, to
  prove the interface.
- **Files on the computer.** Folders the user names are read for tags
  (ID3, Vorbis comments, MP4), covers inside the files or beside them,
  and `.lrc` lyrics; the folders are watched for changes. There is no
  server, so favorites, play counts and playlists are kept by Aurelia
  itself (playlists as `.m3u`, so that other players read them).
  Nothing converts for it either: it needs AAC, ALAC, Opus and Vorbis
  decoded here, the item under Formats above.
- **Spotify**, with its Web API and the user's own sign-in: library,
  playlists, search, and what plays. The API does not give the sound to
  another app. So the way within Spotify's terms is to drive Spotify
  Connect: Spotify's own app, or a speaker, makes the sound, and Aurelia
  shows and controls it, as "Play on another device" already does for
  Jellyfin. The equalizer, normalization, gapless playback, the choice
  of output and downloads would then not apply to Spotify's songs, and
  the app has to say so. Playing them inside Aurelia would take an
  unofficial library, against those terms: not planned. Spotify also
  limits apps it has not approved (few users, some of the API closed),
  so each user may need a key of their own: to be checked when the time
  comes, as it changes.
- **Anything else**, as candidates: Emby (nearly Jellyfin's API), Plex,
  Audiobookshelf for podcasts and audiobooks, internet radio, a folder
  on a network share.

**5. Together, or apart.** A profile is a set of sources with its own
library, queue, Home and history. Apart is one profile per service, and
a switch between them in the sidebar. Together is one profile with
several sources, which asks for more:

- The same album on two services shows once. Copies are matched by
  MusicBrainz IDs where the tags have them, and otherwise by artist,
  album, track number and length; every copy is kept, and one is played
  by preference: a file on the computer, then a download, then a
  lossless server, then the rest. A small mark says where a song is
  from.
- Search and the queue run over all of them.
- A playlist belongs to the service it came from. One that mixes
  services is Aurelia's own, kept on the computer.
- Favorites and plays are written back to the service the copy came
  from.
- What will not mix cleanly: a Spotify song between two others in the
  queue is a handover between Aurelia's sound and Spotify's, with a gap.

**6. Setting up.** The first page offers the services as cards. More
are added later in Settings, and each one asks whether it joins the
library or gets a profile of its own.

**7. In this order**, each step verified before the next: Jellyfin
behind the interface; Navidrome; files on the computer; profiles and
the mixed library; Spotify; the others.

**8. To watch.** Memory and the speed of search with several libraries
at once, measured against the promises at the top. The README's "the
music side of Jellyfin only" changes with it, and so do the screenshots.

## Done

Each entry is written as:

```
- [x] **What was asked** (2026-10-09, 0.3.0, `abc1234`): how it was
      verified.
```

- [x] **Sleep timer** (2026-10-09): the moon of the player's bar: stop in
      5, 15, 30, 45 minutes, 1 or 2 hours (the sound fades out over two
      and a half seconds, then pauses), or at the end of the song, or of
      the album. Verified in the app with the real sound engine: a timer
      of 5 s paused playback at 5 s; "end of the song" set 4 s before the
      end left the song stopped where it ended, while the same run without
      it went on to the next song; tests cover the song, the album (and
      repeat-one not getting round it), the time left, and cancelling.
- [x] **Song details, and how a song is played** (2026-10-09): "Song
      Info…" in the menus of songs: artist, album, track, year, genres,
      length, plays, dates, and the file as the server reads it (format,
      sample rate, bit depth, channels, bit rate, size, path); for the
      song playing, "Playing as": as the file is, or converted by the
      server (to MP3 under the streaming limit, to FLAC for formats it
      cannot decode here), kept as a download, and resampled for the
      output. Verified: tests of the wording for each case and of the
      dialog against a made-up server; read from the real server for two
      songs ("FLAC, 44.1 kHz, 16-bit, stereo, 866 kbps", 26 MB).
- [x] **Genres, and browsing by decade** (2026-10-09): "Browse" in the
      sidebar: every genre of the library (as one if written in two
      cases) and every decade as a tile, each opening its albums, with
      Shuffle. A genre like "R&B/Soul" is found by a slug of its name.
      Verified by tests (grouping, order, slugs, clicking through, a page
      that is not there) and a rendering of the page.
- [x] **What was played, in order, and what was never played** (2026-10-09):
      Songs ▸ sort by Recently Played, Most Played and Never Played (which
      lists only the songs not played). Verified by tests, including a
      song moving to the head as it is played.
- [x] **Song radio, and going on with similar songs** (2026-10-09): "Start
      Radio" in the menus of songs, albums and artists (and on an artist's
      page): fifty songs the server picks as being like it, the song first.
      Settings ▸ Playback ▸ "Keep playing similar songs" (off unless you
      turn it on): when the last song of the queue plays, songs like it are
      added after it, once, without those already in the queue, and not
      past a sleep timer. Verified: the real server's instant mixes of a
      song and an album were read and mapped into the library (12 songs
      each); tests with a made-up server check the request, the seed
      first, songs the library lacks being left out, asking only once, and
      the sleep timer still stopping the music.
- [x] **Playlists made and changed here** (2026-10-09): "Add to Playlist"
      (a submenu, with "New Playlist…") in the menus of songs and albums; a
      "New playlist" button on the Playlists page (also when there are
      none); on a playlist's page, Rename… and Delete Playlist… (asks
      first; the songs stay) in its menu, and Move Up, Move Down and
      Remove from This Playlist in each song's menu; "Save" in the queue
      keeps the queue as a playlist. Verified by tests that drive the real
      menus and dialogs against a server that records every request: the
      method, the path, the query and the body of each. **Not tried on the
      real server**, which is only read here: the Jellyfin calls are those
      of its API as documented (the rename call needs Jellyfin 10.9 or
      later).
- [x] **Lyrics from LRCLIB when the server has none** (2026-10-09):
      Settings ▸ Playback ▸ "Look up missing lyrics" (off unless you turn it
      on, as it tells LRCLIB the artist, title, album and length of the song):
      timed lyrics where it has them, else plain; a song with a .lrc on the
      server keeps the server's. Verified: the parser on LRC with tags,
      several times on one line and untimed text; the request and each kind
      of answer against a made-up server; the fallback flow; and one call to
      the real lrclib.net, whose answer for a well-known song has the shape
      the parser reads.
- [x] **An icon in the menu bar or the tray, and a notification as the song
      changes** (2026-10-09): Settings ▸ Desktop. The icon (the jellyfish,
      black for the menu bar to tint, in the accent elsewhere) opens a menu
      with the song, Play or Pause, Next, Previous, Show Aurelia and Quit; on
      Windows and Linux closing the window then leaves the music playing, as
      on macOS already. Verified on macOS in the running app: the status
      item exists, its menu names the song and changes with Next and Pause,
      it goes when turned off, and clicking Next in it moved playback to the
      next song. **Not verified:** the tray on Windows and Linux (it is
      MyGo's, built for both and vetted); the notification, which macOS only
      shows for a bundled app (the dev build says "not supported on this
      platform" and carries on).
- [x] **Scrobbling to ListenBrainz** (2026-10-09): Settings ▸ Scrobbling:
      your user token (checked, and shown as "Signed in as …"), and a server
      address for one of your own. The song playing is sent as it begins, and
      once more when half of it (or four minutes) has played, never for songs
      under thirty seconds or ones skipped early, and again for a repeat;
      what could not be sent is kept, up to a hundred, and tried each minute.
      Verified by tests of the counting (half, four minutes, skipping, short
      songs, pauses, stalls, repeats) and of the requests against a made-up
      ListenBrainz (the body, the token, a batch after a failure). **Not
      tried against listenbrainz.org**, for want of an account.
- [x] **Similar artists on an artist's page, and their most played songs**
      (2026-10-09): "Fans also like" from the server's own list, those it
      names that the library has; the most played songs were there already.
      Verified: a test with a made-up server (an artist the library lacks is
      left out), and the real server's list for the artist of the song
      playing (seven artists, all of them in the library).
- [x] **Pin albums, artists and playlists to the sidebar** (2026-10-09):
      "Pin to Sidebar" and "Unpin from Sidebar" in their menus, and in the
      menu of the pin itself; a PINNED heading and the entries above the
      playlists, kept between runs, with the name remembered while the
      library is read, and left out when the library no longer has the
      item. Verified by a test through the real menus (including a playlist
      shown in both places, and a pin of a missing album).
- [x] **A look back at what you played most** (2026-10-09): "Your
      listening", from Browse: the plays and the time they add up to, the
      songs, albums and artists most played. Not a "year in review": the
      server counts plays in all, not by year, so it is an all-time
      account. Verified by a test of the sums and the page.
- [x] **Crossfade between songs** (2026-10-09): Settings ▸ Playback ▸
      Crossfade, off or 2 to 12 seconds. The end of a song and the start of
      the next are heard together with equal power; songs that follow each
      other on an album (or a song repeated) are not faded into; a
      crossfade longer than a song fades over the whole of it. Verified:
      the engine was made testable without a sound card, and tests play
      two generated FLAC tracks (440 Hz and 880 Hz) through it: the length
      (two tracks less the overlap), which tone is heard when, the mix in
      the middle (each at 0.354 of its level), that one goes down and the
      other comes up, no click and nothing over full scale, the events, the
      same-album rule, "off" staying gapless, and a crossfade longer than
      the song. They found a real bug (the next song's leftover frames could
      overflow the ring and be dropped) which is fixed; 30 repeated runs
      and the race detector are clean. In the running app, on the real
      device and files: after the fade the next song reports a position of
      4.6 s, as its first four seconds were already heard, and goes on from
      there.
**Released as 0.3.0 (tag `v0.3.0`, commit `1e9d23a`, 2026-10-09)**: every
entry below shipped in it, except where an entry says otherwise. The release
was checked end to end: CI, the update test and the install test passed on
macOS, Windows and Linux; and the real 0.2.0 app, downloaded from the
release, updated itself to 0.3.0 from the published release (`--self-update`,
signature checked): "updated: 0.2.0 -> 0.3.0".

- [x] **An equalizer** (2026-10-09): ten bands from 31 Hz to 16 kHz and a
      preamp, 14 presets and presets of your own (saved, named, deleted),
      one switch, kept between runs, with a curve drawn over the sliders.
      It runs where the device takes the sound, so a slider is heard at
      once and not after the second of sound decoded ahead; the boosts
      turn the sound down by themselves, with a limiter behind, so that
      nothing clips. Verified: unit tests measure the gain of every band
      at its center (±0.15 dB), that other bands are left alone, that a
      flat or off equalizer leaves every sample as it was, that the full
      boost does not pass full scale, and that moving a band makes no
      click; in the app, a song played while the equalizer was turned on,
      changed and off, kept its place; settings survive a restart. Cost:
      about 22 µs per 1,024 frames, and 0.1% of the CPU while playing.
- [x] **Share a song or an album as a picture** (2026-10-09): "Share as
      a Picture…" in the right-click menu of a song, an album and the song
      in the player's bar. A dialog with a live preview; shapes Square
      (1080 × 1080), Story (1080 × 1920) and Wide (1200 × 630); white,
      black, a color of your own (swatches or hex) or a blend of the
      cover's own colors, always dark enough for white text; text that is
      dark on light backgrounds; an optional "Aurelia" mark. Copy puts the
      PNG on the clipboard, Save… writes it. Verified: the pictures were
      rendered for every shape and background and looked at; tests check
      the size, the background at the four corners, the cover's pixels,
      the text colors and a pale cover's blend; right-clicking an album
      and a song and choosing the item opens the dialog (test through the
      app's own menus); the clipboard was read back from macOS and holds a
      1080 × 1080 PNG of the right background. Not tried: the native Save
      panel (its file writing is the same PNG that was inspected).
- [x] **Mono, and balance between left and right** (2026-10-09), in
      Settings ▸ Playback. Verified by unit tests of the samples
      (mono of 1 and 0 is 0.5 in both; balance to the right silences the
      left; half to the left leaves the right at half) and by the rows
      showing and saving in the app.
