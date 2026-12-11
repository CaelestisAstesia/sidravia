package io.github.astesia.sidravia

import io.flutter.embedding.android.FlutterActivity
import io.flutter.embedding.engine.FlutterEngine
import io.flutter.plugin.common.MethodChannel

class MainActivity : FlutterActivity() {
    private var frames: CoreFrameChannel? = null

    override fun configureFlutterEngine(engine: FlutterEngine) {
        super.configureFlutterEngine(engine)
        frames = CoreFrameChannel(engine.dartExecutor.binaryMessenger)
        MethodChannel(engine.dartExecutor.binaryMessenger, "sidravia/android_core")
            .setMethodCallHandler { call, result ->
                when (call.method) {
                    "bootstrap" -> {
                        if (assets.list("")?.contains("mock-profile.json") != true) {
                            result.error("unsupported_platform", null, null)
                        } else {
                            CoreService.bootstrap(applicationContext) { bootstrap ->
                                if (bootstrap == null) {
                                    result.error("bootstrap_failed", null, null)
                                } else {
                                    result.success(bootstrap)
                                }
                            }
                        }
                    }
                    else -> result.notImplemented()
                }
            }
    }

    override fun cleanUpFlutterEngine(engine: FlutterEngine) {
        frames?.close()
        frames = null
        MethodChannel(engine.dartExecutor.binaryMessenger, "sidravia/android_core").setMethodCallHandler(null)
        super.cleanUpFlutterEngine(engine)
    }
}
