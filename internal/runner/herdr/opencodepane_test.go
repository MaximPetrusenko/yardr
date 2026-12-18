package herdr

import "strings"

// opencode 2.5.1's screens, as `herdr pane read` printed them on 18 Dec 2026
// in a yard of its own, its provider a stand-in that answers every prompt.
// The home screens and the dialogs drawn over them (/update, and the first
// start in a home that had not shown this version's notes) are cut 30
// columns narrower than the pane they were read in, the rows and what stands
// on them as they were; the directory of the pane is the placeholder
// ~/work/example. The bar "┃" begins every row of the box its input is
// drawn in, empty rows included, and the messages it took, and a dialog is
// drawn over the middle of the screen: over the home screen the box is there
// too, and over a session it is at the bottom.

// the home screen, empty
const opencodeHome = `                                                       ▄
                      █▀▀█ █▀▀█ █▀▀█ █▀▀▄ █▀▀▀ █▀▀█ █▀▀█ █▀▀█
                      █  █ █  █ █▀▀▀ █  █ █    █  █ █  █ █▀▀▀
                      ▀▀▀▀ █▀▀▀ ▀▀▀▀ ▀▀▀▀ ▀▀▀▀ ▀▀▀▀ ▀▀▀▀ ▀▀▀▀

                             /update to install v2.6.3

    ┃
    ┃  Ask anything… "Fix broken tests"
    ┃
    ┃  Build · Model One Mock
    ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀
    ~/work/example:main                       shift+tab agents  ctrl+p commands
`

// the home screen with a prompt typed in the box
const opencodeTyped = `                                                       ▄
                      █▀▀█ █▀▀█ █▀▀█ █▀▀▄ █▀▀▀ █▀▀█ █▀▀█ █▀▀█
                      █  █ █  █ █▀▀▀ █  █ █    █  █ █  █ █▀▀▀
                      ▀▀▀▀ █▀▀▀ ▀▀▀▀ ▀▀▀▀ ▀▀▀▀ ▀▀▀▀ ▀▀▀▀ ▀▀▀▀

                             /update to install v2.6.3

    ┃
    ┃  half a thought that is long enough to wrap around the edge of the box
    ┃  in a pane that is not so wide, so that its second row shows too and
    ┃  then a third one as well.
    ┃
    ┃  Build · Model One Mock
    ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀
    ~/work/example:main                       shift+tab agents  ctrl+p commands
`

// the update dialog over the home screen
const opencodeUpdate = `                                                        ▄
                       █▀▀█ █▀▀█ █▀▀█ █▀▀▄ █▀▀▀ █▀▀█ █▀▀█ █▀▀█

               Update available                                   esc

               An update is available. After installing, you'll be
               prompted to restart OpenCode.
     ┃
     ┃  Ask                                             Skip  Update
     ┃
     ┃  Build · Model One Mock
     ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀
     ~/work/example:main                       shift+tab agents  ctrl+p commands
`

// the update dialog once it has installed
const opencodeUpdateInstalled = `                                                        ▄
                       █▀▀█ █▀▀█ █▀▀█ █▀▀▄ █▀▀▀ █▀▀█ █▀▀█ █▀▀█

               Update                                             esc

               Update successful! Restart closes OpenCode, then run
               opencode to use the new version.
     ┃
     ┃  Ask                                            Skip  Restart
     ┃
     ┃  Build · Model One Mock
     ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀
     ~/work/example:main                       shift+tab agents  ctrl+p commands
`

// the dialog of what is new over the home screen
const opencodeWhatsNew = `               What's new in 2.5.1                                esc


               Faster desktop tab strip
               The titlebar tab strip no longer does work per tab for
               every other tab, so windows with many open tabs stay
               responsive.

    ┃          Model picker follows other clients
    ┃  Ask a   The composer's model and agent pickers update when
    ┃          another client changes the session's model or agent.
    ┃  Build
    ╹▀▀▀▀▀▀▀                                                            ▀▀▀▀▀▀▀
    ~/work                                                            ommands
                                                             ok enter
`

// a session after its first prompt was taken and answered
const opencodeTaken = `
  ┃
  ┃  Say hello to the yard, in a few words
  ┃

     ok from m-one.

     Build · Model One · 84ms · 16666.7 tok/s



  ┃
  ┃
  ┃
  ┃  Build · Model One Mock
  ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀
  ~/work/example:main                         1.1K (1%)
`

// the update dialog over a session, narrowed to its middle: the dialog is
// centred in the screen, the session's words show at both sides of each of
// its rows, and the input is at the bottom
const opencodeUpdateInSession = `
  ┃

     ok from m-one.

     Build · Model One · 85ms · 8333.3 tok/s

  ┃
  ┃  yardr: 2 new in your inbo                                                            k <seq> throug
  ┃  you handled. Answer mail    Update available                                   esc   h.
  ┃
                                 An update is available. After installing, you'll be
     ok from m-one.              prompted to restart OpenCode.

     Build · Model One · 38ms                                             Skip  Update

  ┃
  ┃  yardr: 3 new in your inbox (mail). Run yardr inbox to read them, and yardr inbox --ack <seq> throug
  ┃  you handled. Answer mail with yardr reply <seq>, the number its inbox line starts with.
  ┃

     ok from m-one.

     Build · Model One · 4.1s · 6250.0 tok/s

  ┃
  ┃
  ┃
  ┃  Build · Model One Mock
  ╹▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀▀
  ~/work/example
`

// opencodeBox is the box of opencode's input as opencodeTyped draws it, with
// rows typed in it (one empty row for none), and opencodeSent a message it
// took as opencodeTaken draws it, with its answer and the line under that.
func opencodeBox(rows ...string) string {
	s := "    ┃\n"
	for _, r := range rows {
		s += strings.TrimRight("    ┃  "+r, " ") + "\n"
	}
	return s + "    ┃\n    ┃  Build · Model One Mock\n    ╹" + strings.Repeat("▀", 40) +
		"\n    ~/work/example:main   shift+tab agents  ctrl+p commands\n"
}

func opencodeSent(rows ...string) string {
	s := "    ┃\n"
	for _, r := range rows {
		s += "    ┃  " + r + "\n"
	}
	return s + "    ┃\n\n       Reading the brief.\n\n       Build · Model One · 84ms\n\n"
}
