package app.bonfire.shell

/** Tracks started activities on the main thread and publishes only foreground transitions. */
internal class ActivityForeground(private val onChange: (Boolean) -> Unit) {
    private val startedActivities = mutableSetOf<Any>()

    @Volatile var foreground = false
        private set

    fun setStarted(activity: Any, started: Boolean) {
        if (started) startedActivities.add(activity) else startedActivities.remove(activity)
        val visible = startedActivities.isNotEmpty()
        if (foreground == visible) return
        foreground = visible
        onChange(visible)
    }
}
