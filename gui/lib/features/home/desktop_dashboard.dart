part of 'home_view.dart';

class _DesktopDashboard extends StatelessWidget {
  const _DesktopDashboard(this.data);
  final HomeViewData data;

  @override
  Widget build(BuildContext context) {
    final colors = Theme.of(context).colorScheme;
    final (
      tint,
      opacity,
    ) = data.authenticating || data.signal == HomeSignal.starting
        ? (colors.primary, .12)
        : switch (data.tone) {
            HomeTone.success => (const Color(0xff53cba8), .15),
            HomeTone.warning => (colors.tertiary, .13),
            HomeTone.error => (colors.error, .12),
            HomeTone.idle => (colors.onSurfaceVariant, .045),
          };
    return DesktopPage(
      title: '仪表盘',
      children: [
        DecoratedBox(
          decoration: DesignEffects.groupDecoration(colors),
          child: AnimatedContainer(
            duration: DesignMotion.duration(context),
            curve: Curves.easeOut,
            decoration: BoxDecoration(
              borderRadius: DesignEffects.groupCorners,
              gradient: LinearGradient(
                colors: [
                  tint.withValues(alpha: opacity),
                  tint.withAlpha(0),
                ],
                stops: const [0, .55],
              ),
            ),
            key: const ValueKey('home-status'),
            constraints: const BoxConstraints(minHeight: 108),
            padding: const EdgeInsets.all(22),
            alignment: Alignment.center,
            child: LayoutBuilder(
              builder: (context, box) {
                final scaler = MediaQuery.textScalerOf(context);
                final longStatus = data.state.runes.length > 4;
                final inline =
                    box.maxWidth >= scaler.scale(longStatus ? 650 : 510);
                final compact = box.maxWidth < scaler.scale(575);
                // Keep the account column steady across the common three- and four-character states.
                final statusWidth = 46 + 4 * scaler.scale(27) + 4;
                final identity = Row(
                  children: [
                    Flexible(
                      flex: longStatus ? 5 : 3,
                      child: ConstrainedBox(
                        constraints: BoxConstraints(minWidth: statusWidth),
                        child: _StatusLabel(
                          title: data.state,
                          tone: data.tone,
                          authenticating: data.authenticating,
                          signal: data.signal,
                        ),
                      ),
                    ),
                    Container(
                      margin: compact
                          ? const EdgeInsets.only(left: 14, right: 6)
                          : const EdgeInsets.only(left: 22, right: 14),
                      width: 1,
                      height: scaler.scale(44),
                      color: colors.onSurface.withValues(alpha: .23),
                    ),
                    Expanded(flex: 2, child: _HomeHeader(data: data)),
                  ],
                );
                final actions = _HomeActions(data: data);
                return inline
                    ? Row(
                        children: [
                          Expanded(child: identity),
                          const SizedBox(width: 12),
                          SizedBox(
                            width: scaler
                                .scale(compact ? 216 : 226)
                                .clamp(216.0, 320.0),
                            child: actions,
                          ),
                        ],
                      )
                    : Column(
                        children: [
                          identity,
                          const SizedBox(height: 16),
                          actions,
                        ],
                      );
              },
            ),
          ),
        ),
        _HomeFeedbackSlot(data: data),
        const SizedBox(height: 16),
        ?data.information,
      ],
    );
  }
}
