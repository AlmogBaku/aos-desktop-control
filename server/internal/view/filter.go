package view

import "strings"

// What a page may send to Selkies. Anything that is in none of these lists is dropped: running a
// command, the app catalogue, and whatever a later Selkies adds.
var (
	// always keeps the picture and the sound going.
	always = words(`SETTINGS CLIENT_FRAME_ACK START_VIDEO STOP_VIDEO PAGE_HIDDEN PAGE_SHOWN REQUEST_KEYFRAME
		START_AUDIO STOP_AUDIO DECODE_PACE LOST_FRAME SET_NATIVE_CURSOR_RENDERING _sent pong _f _l _stats_video
		_stats_audio _arg_fps _rc _crf ab vb _pad _frag _still _pointer_echo p vp`)
	// control needs the person to have control.
	control = words(`kd ku kr kh m m2 pn sf sfe co cw cws cwd cwe cb cbs cbd cbe cr REQUEST_CLIPBOARD`)
	// size changes the screen, so it waits until the person has control.
	size = words(`r s`)
)

// Binary messages begin with one of these; the others are refused.
const (
	microphone = 0x02
	camera     = 0x06
)

type class int

const (
	refused class = iota
	passes
	needsControl
	resizes
)

func classify(msg string) (verb string, c class) {
	verb = msg
	if i := strings.IndexAny(msg, ", "); i >= 0 {
		verb = msg[:i]
	}
	switch {
	case always[verb]:
		return verb, passes
	case control[verb]:
		return verb, needsControl
	case size[verb]:
		return verb, resizes
	}
	return verb, refused
}

func words(s string) map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(s) {
		out[w] = true
	}
	return out
}
