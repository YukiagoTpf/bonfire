package app.bonfire.ui

/**
 * How a foldable is held (docs/architecture.md §5.6). tabletop: half
 * folded with a horizontal hinge, whose top edge is hingeTop pixels down
 * the window.
 */
data class Posture(val tabletop: Boolean = false, val hingeTop: Int = 0)
