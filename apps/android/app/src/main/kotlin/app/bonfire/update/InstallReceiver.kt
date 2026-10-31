package app.bonfire.update

import android.app.NotificationManager
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInstaller
import androidx.core.app.NotificationCompat
import app.bonfire.BonfireApp
import app.bonfire.BuildConfig
import app.bonfire.MainActivity
import app.bonfire.R
import app.bonfire.push.Notifier

/**
 * Hears from the system installer. After an update it runs in the new
 * version: the old process is gone, so it says so with a notification.
 */
class InstallReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        val app = context.applicationContext as BonfireApp
        val build = intent.getLongExtra(EXTRA_BUILD, 0)
        val message = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE).orEmpty()
        when (intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE)) {
            PackageInstaller.STATUS_PENDING_USER_ACTION -> {
                val confirm = intent.getParcelableExtra(Intent.EXTRA_INTENT, Intent::class.java) ?: return
                confirm.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                if (app.foreground) {
                    context.startActivity(confirm)
                } else {
                    // Android does not let a background app open the
                    // confirmation; a notification can.
                    notify(context, "新版本已经下载好", "点按安装", PendingIntent.getActivity(
                        context, 0, confirm, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT,
                    ))
                }
            }
            PackageInstaller.STATUS_SUCCESS -> {
                app.updater.installed(build, null)
                if (build == BuildConfig.VERSION_CODE.toLong()) {
                    val open = Intent(context, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                    notify(context, "Bonfire 已更新", "${BuildConfig.VERSION_NAME}（${BuildConfig.VERSION_CODE}）· 点按打开",
                        PendingIntent.getActivity(context, 0, open, PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT))
                }
            }
            PackageInstaller.STATUS_FAILURE_ABORTED -> app.updater.installed(build, "安装取消了")
            PackageInstaller.STATUS_FAILURE_STORAGE -> app.updater.installed(build, "手机空间不够")
            PackageInstaller.STATUS_FAILURE_CONFLICT, PackageInstaller.STATUS_FAILURE_INCOMPATIBLE ->
                app.updater.installed(build, "装不上（签名或版本不对）：$message")
            else -> app.updater.installed(build, "安装失败：$message")
        }
    }

    private fun notify(context: Context, title: String, text: String, tap: PendingIntent) {
        val nm = context.getSystemService(NotificationManager::class.java)
        if (!nm.areNotificationsEnabled()) return
        val n = NotificationCompat.Builder(context, Notifier.UPDATES)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(title)
            .setContentText(text)
            .setContentIntent(tap)
            .setAutoCancel(true)
            .build()
        nm.notify(TAG, 0, n)
    }

    companion object {
        const val EXTRA_BUILD = "build"
        private const val TAG = "update"
    }
}
