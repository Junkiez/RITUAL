package native

// Options says how to build.
type Options struct {
	// CPU is the processor that the program is for, such as "x86-64-v3". If empty, it
	// is any that wasm works well on, which are those since about 2009.
	CPU string

	// With is for the C compiler: files with rituals that the program summons, as ritual.h
	// declares them, and what those need, such as -lm.
	With []string

	// GPU says whether the program may use the graphics card: "auto" if that is faster, "on"
	// always, and not if it is "off" or empty.
	GPU string

	eager bool // frees memory as often as possible, for tests
	count bool // the program says at the end what the card has done, for tests
}
