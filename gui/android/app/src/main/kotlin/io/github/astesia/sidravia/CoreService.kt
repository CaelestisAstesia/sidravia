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
import java.util.concurrent.Executors

class CoreService : Service() {
    private external fun reserveCore(): Long
    private external fun startCore(run: Long, path: String, iface: String, address: String, prefix: Int): String?
    private external fun awaitCore(run: Long)
    private external fun stopCore(run: Long)
    private external fun releaseCore(run: Long)
    private external fun openNativeFrames(run: Long, generation: String): Long
    private external fun sendNativeFrame(run: Long, id: Long, bytes: ByteArray): Boolean
    private external fun receiveNativeFrame(run: Long, id: Long): ByteArray?
    private external fun closeNativeFrames(run: Long, id: Long)

    internal fun openFrames(generation: String): Long = openNativeFrames(run, generation)
    internal fun sendFrame(id: Long, bytes: ByteArray): Boolean = sendNativeFrame(run, id, bytes)
    internal fun receiveFrame(id: Long): ByteArray? = receiveNativeFrame(run, id)
    internal fun closeFrames(id: Long) = closeNativeFrames(run, id)

    private val main = Handler(Looper.getMainLooper())
    private var run = 0L
    @Volatile private var destroyed = false

    companion object {
        private const val CHANNEL = "sidravia.core.test"
        // Wi-Fi selection binds the Android process. The next Service cannot
        // bind until the prior Service has joined its Core and released Wi-Fi.
        private val coreWorker = Executors.newSingleThreadExecutor()
        private val callbacks = mutableListOf<(String?) -> Unit>()
        private var bootstrapResult: String? = null
        private var serviceOwner: CoreService? = null

        fun activeCore(): CoreService? = if (bootstrapResult != null) serviceOwner else null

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

        private fun completeBootstrap(result: String?) {
            bootstrapResult = result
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
        if (destroyed || run != 0L) return START_NOT_STICKY
        serviceOwner = this
        bootstrapResult = null
        try {
            System.loadLibrary("sidravia_core")
            // Reserve the cancellation target on the main thread, before
            // the worker can be delayed in the executor or platform setup.
            run = reserveCore()
        } catch (_: UnsatisfiedLinkError) {
            finishBootstrap()
            return START_NOT_STICKY
        }
        val current = run
        coreWorker.execute { runCore(current) }
        return START_NOT_STICKY
    }

    private fun runCore(current: Long) {
        var boundNetwork: ConnectivityManager? = null
        try {
            if (destroyed) return
            val connectivity = getSystemService(ConnectivityManager::class.java)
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
                if (destroyed) return
                if (!connectivity.bindProcessToNetwork(network)) continue
                boundNetwork = connectivity
                val result = startCore(current, fixture.path, iface, ipv4, address.prefixLength)
                if (result != null) {
                    main.post {
                        if (!destroyed && serviceOwner === this) completeBootstrap(result)
                    }
                    awaitCore(current)
                }
                return
            }
        } catch (_: Exception) {
            // Treat setup as a bounded bootstrap error. Do not log the descriptor.
        } finally {
            try {
                releaseCore(current)
            } finally {
                try {
                    boundNetwork?.bindProcessToNetwork(null)
                } finally {
                    main.post(::finishBootstrap)
                }
            }
        }
    }

    private fun finishBootstrap() {
        if (destroyed || serviceOwner !== this) return
        // Mark this Service finished before notifying a failed attachment.
        serviceOwner = null
        completeBootstrap(null)
        stopSelf()
    }

    override fun onDestroy() {
        destroyed = true
        if (run != 0L) stopCore(run)
        if (serviceOwner === this) {
            serviceOwner = null
            completeBootstrap(null)
        }
        super.onDestroy()
    }
}
