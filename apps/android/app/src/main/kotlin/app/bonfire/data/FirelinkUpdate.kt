package app.bonfire.data

import bonfire.v1.HubUpdate

/*
 * A newer firelink than the hub runs, found where it checks for releases
 * (docs/protocol.md §3.6). The hub only says so; its owner updates it on
 * the server.
 */

/** What the app announces in its hello for the hub to send HubUpdate events. */
const val HUB_UPDATE_CAP = "hub_update"

/** The command that updates the hub, run on the server. */
const val FIRELINK_UPDATE_COMMAND = "sudo firelink update"

/** A newer build, or null: build 0 is none (an event saying it is gone, an unset field). */
fun HubUpdate?.offered(): HubUpdate? = this?.takeIf { it.build > 0 }

/** "0.4.0（build 412）"; "build 412" without a version. */
fun HubUpdate.label(): String = if (version.isBlank()) "build $build" else "$version（build $build）"

/** The row's line: the version; with several hubs, whose it is first, "home · 0.4.0（build 412）". */
fun firelinkUpdateLine(hubName: String, u: HubUpdate, severalHubs: Boolean): String =
    if (severalHubs) "$hubName · ${u.label()}" else u.label()

/** The hubs with a newer firelink, for an owner device of each: only owners update a hub. */
fun List<HubState>.firelinkUpdates(): List<Pair<HubState, HubUpdate>> =
    mapNotNull { h -> h.firelinkUpdate.offered()?.takeIf { h.account.role == "owner" }?.let { h to it } }
