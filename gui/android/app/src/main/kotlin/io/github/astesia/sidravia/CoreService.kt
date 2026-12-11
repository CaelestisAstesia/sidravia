package io.github.astesia.sidravia

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.app.Service
import android.content.Context
import android.content.Intent
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.os.Build
import android.os.Handler
import android.os.IBinder
import android.os.Looper
import java.io.File
import java.net.Inet4Address

class CoreService : Service() {
    private external fun startCore(path: String, iface: String, address: String, prefix: Int): String?
    private external fun awaitCore()
    private external fun stopCore()
    external fun openFrames(): Long
    external fun sendFrame(id: Long, bytes: ByteArray): Boolean
    external fun receiveFrame(id: Long): ByteArray?
    external fun closeFrames(id: Long)

    private val main = Handler(Looper.getMainLooper())
    private var running = false
    private var nativeLoaded = false

    companion object {
        private const val CHANNEL = "sidravia.core.test"
        private val callbacks = mutableListOf<(String?) -> Unit>()
        private var bootstrapResult: String? = null
        private var activeService: CoreService? = null

        fun activeCore(): CoreService? = activeService

        // The Activity and Service call these entry points from the main thread.
        fun bootstrap(context: Context, respond: (String?) -> Unit) {
            bootstrapResult?.let { result ->
                respond(result)
                return
            }
            callbacks.add(respond)
            if (callbacks.size != 1) return
            val launch = Intent(context, CoreService::class.java)
            try {
                if (Build.VERSION.SDK_INT >= 26) context.startForegroundService(launch)
                else context.startService(launch)
            } catch (_: IllegalStateException) {
                completeBootstrap(null)
            }
        }

        private fun completeBootstrap(result: String?, service: CoreService? = null) {
            bootstrapResult = result
            activeService = service
            val waiters = callbacks.toList()
            callbacks.clear()
            waiters.forEach { respond -> respond(result) }
        }
    }

    override fun onBind(intent: Intent?): IBinder? = null

    override fun onCreate() {
        super.onCreate()
        val notification = if (Build.VERSION.SDK_INT >= 26) {
            val channel = NotificationChannel(CHANNEL, "Sidravia test connection", NotificationManager.IMPORTANCE_LOW)
            getSystemService(NotificationManager::class.java).createNotificationChannel(channel)
            Notification.Builder(this, CHANNEL)
        } else {
            Notification.Builder(this)
        }
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        startForeground(1, notification.setContentTitle("Sidravia Wi-Fi test")
            .setContentIntent(open).setSmallIcon(android.R.drawable.ic_dialog_info).build())
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startID: Int): Int {
        if (running) return START_NOT_STICKY
        running = true
        try {
            System.loadLibrary("sidravia_core")
            nativeLoaded = true
        } catch (_: UnsatisfiedLinkError) {
            completeBootstrap(null)
            stopSelf()
            return START_NOT_STICKY
        }
        Thread(::runCore, "sidravia-core").start()
        return START_NOT_STICKY
    }

    private fun runCore() {
        val connectivity = getSystemService(ConnectivityManager::class.java)
        try {
            val fixture = File(filesDir, "core-fixture")
            val profiles = File(fixture, "institution-profiles")
            check(profiles.isDirectory || profiles.mkdirs())
            val profile = File(profiles, "mock.json")
            assets.open("mock-profile.json").use { input -> profile.outputStream().use(input::copyTo) }
            for (network in connectivity.allNetworks) {
                val capabilities = connectivity.getNetworkCapabilities(network) ?: continue
                if (!capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI)) continue
                val properties = connectivity.getLinkProperties(network) ?: continue
                val iface = properties.interfaceName ?: continue
                val address = properties.linkAddresses.firstOrNull { it.address is Inet4Address } ?: continue
                val ipv4 = address.address.hostAddress ?: continue
                // The internal test APK directs its own process to the isolated Wi-Fi network.
                if (!connectivity.bindProcessToNetwork(network)) continue
                val result = startCore(fixture.path, iface, ipv4, address.prefixLength)
                main.post { completeBootstrap(result, if (result != null) this else null) }
                awaitCore()
                return
            }
        } catch (_: Exception) {
            // Treat setup as a bounded bootstrap error. Do not log the descriptor.
        } finally {
            connectivity.bindProcessToNetwork(null)
            main.post {
                completeBootstrap(null)
                stopSelf()
            }
        }
    }

    override fun onDestroy() {
        if (nativeLoaded) stopCore()
        completeBootstrap(null)
        super.onDestroy()
    }
}
