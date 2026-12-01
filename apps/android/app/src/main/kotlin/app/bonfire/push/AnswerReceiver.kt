package app.bonfire.push

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import app.bonfire.BonfireApp
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull

/**
 * A notification button: connects to the hub if need be and answers the
 * card, within the few seconds a receiver gets.
 */
class AnswerReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val a = CardAnswer.from(intent) ?: return
        val app = context.applicationContext as BonfireApp
        Notifier.answering(context, a)
        val done = goAsync()
        app.scope.launch {
            try {
                val why = withTimeoutOrNull(BUDGET) { app.answer(a) } ?: "未确认回答结果，请打开 App 查看"
                if (why.isEmpty()) Notifier.answered(context, a) else Notifier.failed(context, a, why)
            } finally {
                done.finish()
            }
        }
    }

    private companion object {
        /** Receivers have about ten seconds. */
        const val BUDGET = 9_000L
    }
}
