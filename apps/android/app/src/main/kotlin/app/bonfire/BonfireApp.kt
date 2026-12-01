package app.bonfire

import android.app.Application
import app.bonfire.data.Files
import app.bonfire.data.Hubs
import app.bonfire.data.Personas
import app.bonfire.data.RepoFaces
import app.bonfire.push.CardAnswer
import app.bonfire.push.Notifier
import app.bonfire.push.Push
import app.bonfire.shell.ShellController
import app.bonfire.update.Updater
import kotlinx.coroutines.MainScope

class BonfireApp : Application() {
    val scope = MainScope()
    lateinit var hubs: Hubs
        private set
    lateinit var push: Push
        private set
    lateinit var updater: Updater
        private set
    internal lateinit var shell: ShellController
        private set

    val foreground get() = shell.foreground

    override fun onCreate() {
        super.onCreate()
        Notifier.channels(this)
        Files.init(this)
        Personas.init(this)
        RepoFaces.init(this)
        push = Push(this)
        hubs = Hubs(this, scope, push, shell = true)
        updater = Updater(this, scope, hubs)
        shell = ShellController(this)
    }

    /** Answers a card from a notification button: "" when it counts, else why not. */
    suspend fun answer(a: CardAnswer): String = shell.answer(a)
}
