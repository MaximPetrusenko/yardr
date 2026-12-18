package pack

// FrameForIn is frameForIn, for the tests of package pack_test that stand a
// default line of their own in for the one the binary embeds: the embedded
// one gains a frame for a kind in the beads that write it, and a test of how
// a kind falls back to the default line must not move with it.
var FrameForIn = frameForIn
