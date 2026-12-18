import 'package:sidravia_gui/shared/widgets/desktop_layout.dart';
import 'package:sidravia_gui/shared/theme/design_effects.dart';
import 'package:sidravia_gui/platform/sidravia_platform.dart';

import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter/material.dart';
import 'package:flutter/services.dart';

abstract final class SidraviaWindowCommands {
  static const channel = MethodChannel('sidravia/window');
  static Future<void> minimize() => channel.invokeMethod<void>('minimize');
  static Future<void> beginDrag() => channel.invokeMethod<void>('beginDrag');
  static Future<void> toggleMaximize() =>
      channel.invokeMethod<void>('toggleMaximize');
  static Future<void> close() => channel.invokeMethod<void>('close');
  static Future<Map<Object?, Object?>> diagnostics() async =>
      await channel.invokeMapMethod<Object?, Object?>('diagnostics') ?? {};
}

/// Root Navigator covers the whole window, including the frame, for dialogs.
/// Native hit testing must respect the same modal barrier as Flutter.
class SidraviaWindowObserver extends NavigatorObserver {
  void _sync(Route<dynamic>? route) {
    if (supportsNativeWindowFrame(defaultTargetPlatform)) {
      unawaited(
        SidraviaWindowCommands.channel
            .invokeMethod<void>('setModalBlocked', route is PopupRoute)
            .catchError((Object _) {}),
      );
    }
  }

  @override
  void didPush(Route<dynamic> route, Route<dynamic>? previousRoute) =>
      _sync(route);
  @override
  void didPop(Route<dynamic> route, Route<dynamic>? previousRoute) =>
      _sync(previousRoute);
  @override
  void didReplace({Route<dynamic>? newRoute, Route<dynamic>? oldRoute}) =>
      _sync(newRoute);
}

class SidraviaWindowFrame extends StatefulWidget {
  const SidraviaWindowFrame({super.key, required this.child, this.platform});
  final Widget child;
  final TargetPlatform? platform;
  @override
  State<SidraviaWindowFrame> createState() => _SidraviaWindowFrameState();
}

class _SidraviaWindowFrameState extends State<SidraviaWindowFrame>
    with WidgetsBindingObserver {
  bool _active = true;

  @override
  void didChangeAppLifecycleState(AppLifecycleState state) {
    final active = state == AppLifecycleState.resumed;
    if (_active != active) setState(() => _active = active);
  }

  // The native hit regions in gui/native/frame_geometry.h use the same geometry.
  static const double _topHeight = 46;
  static const double _controlWidth = 36;
  static const Size _controlSize = Size(_controlWidth, 32);
  static const double _controlGap = 2;
  static const double _controlInset = 10;
  // The painted X ends 14 logical pixels inside its 36-pixel button.
  static const double _titleInset = _controlInset + 14;
  // The title ends 6 logical pixels before the three caption controls.
  static const double _titleRightInset =
      _controlInset + 3 * _controlWidth + 2 * _controlGap + 6;

  bool _maximized = false, _hovered = false, _pressed = false;
  String? _error;
  bool _configured = false;
  final _maximizeTooltip = GlobalKey<TooltipState>();
  Brightness? _brightness;
  bool get _desktop =>
      supportsNativeWindowFrame(widget.platform ?? defaultTargetPlatform);
  @override
  void initState() {
    super.initState();
    if (_desktop) {
      final binding = WidgetsBinding.instance;
      binding.addObserver(this);
      _active = binding.lifecycleState != AppLifecycleState.inactive;
      SidraviaWindowCommands.channel.setMethodCallHandler((call) async {
        if (call.method == 'stateChanged') _update(call.arguments);
      });
      unawaited(_configure());
    }
  }

  Future<void> _configure() async {
    try {
      final state = await SidraviaWindowCommands.channel.invokeMethod<Object?>(
        'configureFrame',
        true,
      );
      if (!mounted) return;
      if (state is! Map || state['customFrame'] != true) {
        setState(() => _error = '窗口初始化失败：自绘窗口未启用');
        return;
      }
      setState(() => _configured = true);
      _update(state);
    } on MissingPluginException {
      // An explicit platform override is a preview, not operational native success.
      if (mounted) {
        setState(() {
          _configured = const {
            TargetPlatform.windows,
            TargetPlatform.linux,
          }.contains(widget.platform);
          _error = '当前环境没有桌面窗口控制';
        });
      }
    } on PlatformException catch (e) {
      if (mounted) setState(() => _error = '窗口初始化失败：${e.message ?? e.code}');
    }
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final brightness = Theme.of(context).brightness;
    if (_desktop && _brightness != brightness) {
      _brightness = brightness;
      unawaited(
        SidraviaWindowCommands.channel
            .invokeMethod<void>('setDarkMode', brightness == Brightness.dark)
            .catchError((Object error) {
              if (error is PlatformException && mounted) {
                setState(
                  () => _error = '窗口主题更新失败：${error.message ?? error.code}',
                );
              }
            }),
      );
    }
  }

  void _update(Object? value) {
    if (!mounted || value is! Map) return;
    final wasHovered = _hovered;
    setState(() {
      _maximized = value['maximized'] == true;
      _hovered = value['maximizeHovered'] == true;
      _pressed = value['maximizePressed'] == true;
    });
    if (_hovered && !wasHovered) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && _hovered) {
          _maximizeTooltip.currentState?.ensureTooltipVisible();
        }
      });
    } else if (!_hovered && wasHovered) {
      Tooltip.dismissAllToolTips();
    }
  }

  Future<void> _command(Future<void> Function() action) async {
    try {
      await action();
      if (mounted) setState(() => _error = null);
    } on PlatformException catch (e) {
      if (mounted) setState(() => _error = '窗口操作失败：${e.message ?? e.code}');
    } on MissingPluginException {
      if (mounted) setState(() => _error = '当前环境没有桌面窗口控制');
    }
  }

  @override
  void dispose() {
    WidgetsBinding.instance.removeObserver(this);
    if (_desktop) SidraviaWindowCommands.channel.setMethodCallHandler(null);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (!_desktop) return widget.child;
    if (!_configured) {
      if (_error == null) return widget.child;
      return Column(
        children: [
          Text(
            _error!,
            style: TextStyle(color: Theme.of(context).colorScheme.error),
          ),
          Expanded(child: widget.child),
        ],
      );
    }
    final scheme = Theme.of(context).colorScheme;
    // Each native host owns compositor interaction; controls share this layout.
    final frame = Material(
      color: Theme.of(context).scaffoldBackgroundColor,
      child: Column(
        children: [
          SizedBox(
            key: const ValueKey('window-top'),
            height: _topHeight,
            child: Stack(
              children: [
                Positioned.fill(
                  child: LayoutBuilder(
                    builder: (context, box) {
                      if (!DesktopLayout.fits(context, box.maxWidth)) {
                        return const SizedBox.shrink();
                      }
                      return Align(
                        alignment: Alignment.centerLeft,
                        child: Container(
                          width: DesktopLayout.sidebarWidth,
                          decoration: DesignEffects.sidebar(scheme),
                        ),
                      );
                    },
                  ),
                ),
                // Native hit testing owns drag, resize, and double-click.
                Positioned(
                  top: _controlInset,
                  right: _controlInset,
                  child: Row(
                    children: [
                      _control(
                        '最小化',
                        Icons.remove,
                        SidraviaWindowCommands.minimize,
                      ),
                      const SizedBox(width: _controlGap),
                      _control(
                        _maximized ? '还原' : '最大化',
                        _maximized ? Icons.filter_none : Icons.crop_square,
                        SidraviaWindowCommands.toggleMaximize,
                        tooltipKey: _maximizeTooltip,
                        hovered: _hovered,
                        pressed: _pressed,
                      ),
                      const SizedBox(width: _controlGap),
                      _control(
                        '关闭',
                        Icons.close,
                        SidraviaWindowCommands.close,
                        close: true,
                      ),
                    ],
                  ),
                ),
                if (_error == null)
                  Positioned(
                    left: _titleInset,
                    right: _titleRightInset,
                    top: _controlInset,
                    height: _controlSize.height,
                    child: IgnorePointer(
                      child: LayoutBuilder(
                        builder: (context, box) {
                          final wide = DesktopLayout.fits(
                            context,
                            box.maxWidth + _titleInset + _titleRightInset,
                          );
                          final scale =
                              MediaQuery.textScalerOf(context).scale(14) / 14;
                          return Opacity(
                            opacity: _active ? 1 : .62,
                            child: Align(
                              alignment: Alignment.centerLeft,
                              child: SizedBox(
                                width: wide
                                    ? DesktopLayout.sidebarWidth -
                                          _titleInset -
                                          12
                                    : box.maxWidth,
                                child: Row(
                                  children: [
                                    if (wide && scale <= 1.35) ...[
                                      Image.asset(
                                        'linux/runner/resources/sidravia.png',
                                        width: 22,
                                        height: 22,
                                        excludeFromSemantics: true,
                                        filterQuality: FilterQuality.medium,
                                      ),
                                      const SizedBox(width: 8),
                                    ],
                                    Flexible(
                                      child: Text(
                                        'Sidravia',
                                        maxLines: 1,
                                        overflow: TextOverflow.ellipsis,
                                        style: TextStyle(
                                          fontSize: 14,
                                          height: 1.2,
                                          fontWeight: FontWeight.w600,
                                          color: wide
                                              ? scheme.onSurface
                                              : scheme.onSurfaceVariant,
                                        ),
                                      ),
                                    ),
                                  ],
                                ),
                              ),
                            ),
                          );
                        },
                      ),
                    ),
                  )
                else
                  Positioned(
                    left: 8,
                    top: 4,
                    right: _titleRightInset,
                    child: Text(
                      _error!,
                      maxLines: 2,
                      style: TextStyle(fontSize: 10, color: scheme.error),
                    ),
                  ),
              ],
            ),
          ),
          Expanded(child: widget.child),
        ],
      ),
    );
    if ((widget.platform ?? defaultTargetPlatform) != TargetPlatform.linux ||
        _maximized) {
      return frame;
    }
    // Flutter owns edge cursors; GTK capture owns the actual resize grab.
    return Stack(
      fit: StackFit.expand,
      children: [
        frame,
        _resizeCursor(
          'resize-top',
          SystemMouseCursors.resizeUpDown,
          top: 0,
          left: 5,
          right: 5,
          height: 5,
        ),
        _resizeCursor(
          'resize-bottom',
          SystemMouseCursors.resizeUpDown,
          bottom: 0,
          left: 5,
          right: 5,
          height: 5,
        ),
        _resizeCursor(
          'resize-left',
          SystemMouseCursors.resizeLeftRight,
          top: 5,
          bottom: 5,
          left: 0,
          width: 5,
        ),
        _resizeCursor(
          'resize-right',
          SystemMouseCursors.resizeLeftRight,
          top: 5,
          bottom: 5,
          right: 0,
          width: 5,
        ),
        _resizeCursor(
          'resize-top-left',
          SystemMouseCursors.resizeUpLeftDownRight,
          top: 0,
          left: 0,
          width: 5,
          height: 5,
        ),
        _resizeCursor(
          'resize-top-right',
          SystemMouseCursors.resizeUpRightDownLeft,
          top: 0,
          right: 0,
          width: 5,
          height: 5,
        ),
        _resizeCursor(
          'resize-bottom-left',
          SystemMouseCursors.resizeUpRightDownLeft,
          bottom: 0,
          left: 0,
          width: 5,
          height: 5,
        ),
        _resizeCursor(
          'resize-bottom-right',
          SystemMouseCursors.resizeUpLeftDownRight,
          bottom: 0,
          right: 0,
          width: 5,
          height: 5,
        ),
      ],
    );
  }

  Widget _resizeCursor(
    String name,
    MouseCursor cursor, {
    double? top,
    double? bottom,
    double? left,
    double? right,
    double? width,
    double? height,
  }) => Positioned(
    top: top,
    bottom: bottom,
    left: left,
    right: right,
    width: width,
    height: height,
    child: MouseRegion(
      key: ValueKey(name),
      cursor: cursor,
      child: const SizedBox.expand(),
    ),
  );

  Widget _control(
    String label,
    IconData icon,
    Future<void> Function() command, {
    GlobalKey<TooltipState>? tooltipKey,
    bool close = false,
    bool hovered = false,
    bool pressed = false,
  }) {
    final scheme = Theme.of(context).colorScheme;
    return TextButton(
      onPressed: () => _command(command),
      style: ButtonStyle(
        visualDensity: VisualDensity.standard,
        tapTargetSize: MaterialTapTargetSize.shrinkWrap,
        padding: const WidgetStatePropertyAll(EdgeInsets.zero),
        minimumSize: const WidgetStatePropertyAll(_controlSize),
        maximumSize: const WidgetStatePropertyAll(_controlSize),
        shape: WidgetStatePropertyAll(
          RoundedRectangleBorder(borderRadius: BorderRadius.circular(8)),
        ),
        side: WidgetStateProperty.resolveWith(
          (states) => states.contains(WidgetState.focused)
              ? BorderSide(color: scheme.primary)
              : BorderSide.none,
        ),
        foregroundColor: WidgetStateProperty.resolveWith(
          (states) =>
              close &&
                  (states.contains(WidgetState.hovered) ||
                      states.contains(WidgetState.pressed))
              ? scheme.error
              : (hovered ||
                        pressed ||
                        states.contains(WidgetState.hovered) ||
                        states.contains(WidgetState.focused)
                    ? scheme.onSurface
                    : scheme.onSurfaceVariant.withValues(
                        alpha: _active ? 1 : .62,
                      )),
        ),
        backgroundColor: WidgetStateProperty.resolveWith((states) {
          final active =
              hovered ||
              pressed ||
              states.contains(WidgetState.hovered) ||
              states.contains(WidgetState.pressed) ||
              states.contains(WidgetState.focused);
          if (!active) return Colors.transparent;
          return close
              ? scheme.error.withValues(alpha: .16)
              : (pressed || states.contains(WidgetState.pressed)
                    ? Color.alphaBlend(
                        scheme.onSurface.withValues(alpha: .08),
                        scheme.surfaceContainerHighest,
                      )
                    : scheme.surfaceContainerHighest);
        }),
      ),
      child: Tooltip(
        key: tooltipKey,
        message: label,
        child: Semantics(
          label: label,
          child: Builder(
            builder: (buttonContext) => CustomPaint(
              size: const Size(17, 17),
              painter: _WindowGlyph(
                icon,
                IconTheme.of(buttonContext).color ?? scheme.onSurfaceVariant,
              ),
            ),
          ),
        ),
      ),
    );
  }
}

// Original HTML SVG paths, using its 24-unit viewBox and 17px control icon.
class _WindowGlyph extends CustomPainter {
  const _WindowGlyph(this.icon, this.color);
  final IconData icon;
  final Color color;
  @override
  void paint(Canvas canvas, Size size) {
    canvas.scale(size.width / 24, size.height / 24);
    final paint = Paint()
      ..color = color
      ..style = PaintingStyle.stroke
      ..strokeWidth = 1.75
      ..strokeCap = StrokeCap.round
      ..strokeJoin = StrokeJoin.round;
    if (icon == Icons.remove) {
      canvas.drawLine(const Offset(6, 12.5), const Offset(18, 12.5), paint);
    } else if (icon == Icons.close) {
      canvas.drawLine(const Offset(7.5, 7.5), const Offset(16.5, 16.5), paint);
      canvas.drawLine(const Offset(16.5, 7.5), const Offset(7.5, 16.5), paint);
    } else if (icon == Icons.filter_none) {
      canvas.drawRRect(
        RRect.fromRectAndRadius(
          const Rect.fromLTWH(8, 5, 11, 11),
          const Radius.circular(.6),
        ),
        paint,
      );
      canvas.drawRRect(
        RRect.fromRectAndRadius(
          const Rect.fromLTWH(5, 8, 11, 11),
          const Radius.circular(.6),
        ),
        paint,
      );
    } else {
      canvas.drawRRect(
        RRect.fromRectAndRadius(
          const Rect.fromLTWH(6.5, 6.5, 11, 11),
          const Radius.circular(.6),
        ),
        paint,
      );
    }
  }

  @override
  bool shouldRepaint(_WindowGlyph oldDelegate) =>
      oldDelegate.icon != icon || oldDelegate.color != color;
}
