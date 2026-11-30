package app.bonfire.push

import app.bonfire.BonfireApp
import app.bonfire.data.Spaces
import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import kotlinx.coroutines.launch

/** Receives the hub's pushes (docs/protocol.md §13.3). */
class PushService : FirebaseMessagingService() {
    override fun onMessageReceived(message: RemoteMessage) {
        val app = application as BonfireApp
        val hub = Spaces.pushHubId(message.data)
        if (hub != null) {
            // A hub this phone has left may still have the token.
            if (!app.hubs.paired(hub)) return
        } else if (message.data["kind"] != "dismiss") {
            return
        }
        Notifier.show(this, message.data)
    }

    override fun onNewToken(token: String) {
        val app = application as BonfireApp
        app.push.newToken(token)
        app.scope.launch { app.hubs.refreshPush() }
    }
}
