import 'package:sidravia_gui/preferences/gui_settings.dart';
import 'package:sidravia_gui/shared/theme/design_effects.dart';
import 'package:sidravia_gui/shared/theme/design_metrics.dart';
import 'package:flutter/material.dart';
import 'package:flutter/foundation.dart';

part 'palette.dart';

abstract final class AppColors {
  static const bgLight = Color(0xFFEEF0F3);
  static const surfaceLight = Color(0xFFFFFFFF);
  static const surface2Light = Color(0xFFEDF2FA);
  static const inkLight = Color(0xFF182940);
  static const mutedLight = Color(0xFF4C607E);
  static const lineLight = Color(0xFFD1DAEA);
  static const lineSoftLight = Color(0xFFE2E8F3);
  static const accent = Color(0xFF2E5592);
  static const accentSoftLight = Color(0xFFDCE8FC);
  static const success = Color(0xFF1D634C);
  static const warning = Color(0xFF9A6716);
  static const danger = Color(0xFFA34149);
  static const bgDark = Color(0xFF181A1E);
  static const surfaceDark = Color(0xFF222428);
  static const surface2Dark = Color(0xFF2D3035);
  static const inkDark = Color(0xFFEDF0F3);
  static const mutedDark = Color(0xFFB5BBC4);
  static const lineDark = Color(0xFF555A64);
  static const lineSoftDark = Color(0xFF393D43);
  static const accentDark = Color(0xFFAAC5F5);
  static const accentSoftDark = Color(0xFF303D50);
  static const successDark = Color(0xFFA2D4BB);
  static const warningDark = Color(0xFFE2B45F);
  static const dangerDark = Color(0xFFF0B1B8);
}

// Keep custom control styles on Flutter's platform font policy without
// importing the typography's color, size or weight into those controls.
TextStyle _systemFont() {
  final text = Typography.material2021(platform: defaultTargetPlatform)
      .black
      .bodyMedium!;
  return TextStyle(
    fontFamily: text.fontFamily,
    fontFamilyFallback: text.fontFamilyFallback,
  );
}

abstract final class AppButtonStyles {
  static const _actionShape = RoundedRectangleBorder(
    borderRadius: BorderRadius.all(Radius.circular(DesignMetrics.actionRadius)),
  );

  static const inlineActionHorizontalPadding = 10.0;

  static TextStyle get inlineActionText => _systemFont().copyWith(
    fontSize: DesignMetrics.valueFont,
    fontWeight: FontWeight.w600,
    height: 1.35,
    letterSpacing: 0,
    leadingDistribution: TextLeadingDistribution.even,
  );

  static ButtonStyle inlineAction(BuildContext context) {
    final touch = DesignMetrics.isTouchPlatform(Theme.of(context).platform);
    return ButtonStyle(
      minimumSize: const WidgetStatePropertyAll(
        Size(0, DesignMetrics.inlineButtonMinHeight),
      ),
      padding: const WidgetStatePropertyAll(
        EdgeInsets.symmetric(
          horizontal: inlineActionHorizontalPadding,
          vertical: 4,
        ),
      ),
      tapTargetSize: touch
          ? MaterialTapTargetSize.padded
          : MaterialTapTargetSize.shrinkWrap,
      visualDensity: VisualDensity.standard,
      alignment: Alignment.center,
      textStyle: WidgetStatePropertyAll(inlineActionText),
    );
  }

  static ButtonStyle get primary => FilledButton.styleFrom(
    minimumSize: const Size(0, DesignMetrics.buttonMinHeight),
    visualDensity: VisualDensity.standard,
    alignment: Alignment.center,
    padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
    shape: _actionShape,
    textStyle: _systemFont().copyWith(
      fontSize: DesignMetrics.bodyFont,
      fontWeight: FontWeight.w600,
      height: 1.3,
      leadingDistribution: TextLeadingDistribution.even,
    ),
    backgroundColor: AppColors.accent,
    foregroundColor: Colors.white,
  );
  static ButtonStyle get secondary => OutlinedButton.styleFrom(
    minimumSize: const Size(0, DesignMetrics.buttonMinHeight),
    visualDensity: VisualDensity.standard,
    alignment: Alignment.center,
    padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 8),
    shape: _actionShape,
    side: const BorderSide(color: AppColors.lineLight),
    backgroundColor: AppColors.surfaceLight,
    foregroundColor: AppColors.inkLight,
    textStyle: _systemFont().copyWith(
      fontSize: DesignMetrics.bodyFont,
      fontWeight: FontWeight.w600,
      height: 1.3,
      leadingDistribution: TextLeadingDistribution.even,
    ),
  );
}

abstract final class AppTheme {
  static ThemeData light([GuiPalette palette = GuiPalette.classic]) =>
      _build(Brightness.light, palette);
  static ThemeData dark([GuiPalette palette = GuiPalette.classic]) =>
      _build(Brightness.dark, palette);

  static Color accent(GuiPalette palette, Brightness brightness) =>
      _scheme(brightness, palette).primary;

  static ColorScheme _scheme(Brightness brightness, GuiPalette palette) {
    final dark = brightness == Brightness.dark;
    final base = ColorScheme(
      surfaceContainer: dark
          ? const Color(0xff242830)
          : const Color(0xfffdfdfe),
      surfaceContainerLowest: dark ? AppColors.bgDark : AppColors.bgLight,
      surfaceDim: Color.alphaBlend(
        dark ? const Color(0x22b0c3ef) : const Color(0x4effffff),
        dark ? AppColors.bgDark : AppColors.bgLight,
      ),
      brightness: brightness,
      primary: dark ? AppColors.accentDark : AppColors.accent,
      onPrimary: dark ? const Color(0xFF182536) : Colors.white,
      primaryContainer: dark
          ? AppColors.accentSoftDark
          : AppColors.accentSoftLight,
      onPrimaryContainer: dark ? AppColors.inkDark : AppColors.inkLight,
      secondary: dark ? AppColors.mutedDark : AppColors.mutedLight,
      onSecondary: dark ? AppColors.inkLight : Colors.white,
      secondaryContainer: dark
          ? AppColors.surface2Dark
          : AppColors.surface2Light,
      onSecondaryContainer: dark ? AppColors.inkDark : AppColors.inkLight,
      tertiary: dark ? AppColors.warningDark : AppColors.warning,
      onTertiary: dark ? const Color(0xFF2B210D) : Colors.white,
      tertiaryContainer: dark
          ? const Color(0xFF3B3019)
          : const Color(0xFFF9F0DD),
      onTertiaryContainer: dark ? AppColors.inkDark : AppColors.inkLight,
      error: dark ? AppColors.dangerDark : AppColors.danger,
      onError: Colors.white,
      errorContainer: dark ? const Color(0xFF402D32) : const Color(0xFFF9E7EA),
      onErrorContainer: dark ? AppColors.inkDark : AppColors.inkLight,
      surface: dark ? AppColors.surfaceDark : AppColors.surfaceLight,
      surfaceContainerLow: dark ? const Color(0xFF27292D) : Colors.white,
      onSurface: dark ? AppColors.inkDark : AppColors.inkLight,
      surfaceContainerHighest: dark
          ? AppColors.surface2Dark
          : AppColors.surface2Light,
      onSurfaceVariant: dark ? AppColors.mutedDark : AppColors.mutedLight,
      outline: dark ? AppColors.lineDark : AppColors.lineLight,
      outlineVariant: dark ? AppColors.lineSoftDark : AppColors.lineSoftLight,
      shadow: const Color(0x1F172432),
      scrim: Colors.black,
      inverseSurface: dark ? AppColors.surfaceLight : AppColors.surfaceDark,
      onInverseSurface: dark ? AppColors.inkLight : AppColors.inkDark,
      inversePrimary: dark ? AppColors.accent : AppColors.accentDark,
    );
    return _applyPalette(base, palette);
  }

  static ThemeData forView(
    BuildContext context,
    Brightness brightness,
    GuiPalette palette,
  ) => _build(
    brightness,
    palette,
    highContrast: MediaQuery.highContrastOf(context),
  );

  static ThemeData _build(
    Brightness brightness,
    GuiPalette palette, {
    bool highContrast = false,
  }) {
    final base = _scheme(brightness, palette);
    final ink = brightness == Brightness.dark ? Colors.white : Colors.black;
    final scheme = highContrast
        ? base.copyWith(
            onSurface: ink,
            onSurfaceVariant: ink,
            outline: base.onSurfaceVariant,
            outlineVariant: Color.alphaBlend(
              ink.withValues(alpha: .48),
              base.surfaceContainer,
            ),
          )
        : base;
    final desktop = !DesignMetrics.isTouchPlatform(defaultTargetPlatform);
    WidgetStateProperty<Color?>? feedback(Color color) {
      if (!desktop) return null;
      return WidgetStateProperty.resolveWith((states) {
        if (states.contains(WidgetState.disabled)) return Colors.transparent;
        if (states.contains(WidgetState.pressed)) {
          return color.withValues(alpha: .16);
        }
        if (states.contains(WidgetState.hovered)) {
          return color.withValues(alpha: .08);
        }
        return Colors.transparent;
      });
    }

    WidgetStateProperty<BorderSide?>? ring(Color color) {
      if (!desktop) return null;
      return WidgetStateProperty.resolveWith(
        (states) =>
            states.contains(WidgetState.focused) &&
                !states.contains(WidgetState.disabled)
            ? BorderSide(color: color, width: 2)
            : null,
      );
    }

    final focusSide = ring(scheme.primary);
    return ThemeData(
      iconButtonTheme: IconButtonThemeData(style: ButtonStyle(side: focusSide)),
      menuButtonTheme: MenuButtonThemeData(style: ButtonStyle(side: focusSide)),
      useMaterial3: true,
      brightness: brightness,
      colorScheme: scheme,
      scaffoldBackgroundColor: scheme.surfaceContainerLowest,
      dividerColor: scheme.outlineVariant,
      textTheme: const TextTheme(
        bodyLarge: TextStyle(fontSize: 16, height: 1.2),
        bodyMedium: TextStyle(fontSize: DesignMetrics.bodyFont, height: 1.55),
        bodySmall: TextStyle(fontSize: DesignMetrics.valueFont, height: 1.45),
      ).apply(bodyColor: scheme.onSurface, displayColor: scheme.onSurface),
      dialogTheme: DialogThemeData(
        backgroundColor: DesignEffects.cardFill(scheme),
        surfaceTintColor: Colors.transparent,
        elevation: 10,
        shadowColor: DesignEffects.cardShadow(scheme),
        shape: const RoundedRectangleBorder(
          borderRadius: DesignEffects.groupCorners,
        ),
        titleTextStyle: _systemFont().copyWith(
          fontSize: DesignMetrics.dialogTitleFont,
          fontWeight: FontWeight.w700,
          color: scheme.onSurface,
        ),
        contentTextStyle: _systemFont().copyWith(
          fontSize: DesignMetrics.bodyFont,
          height: 1.55,
          color: scheme.onSurfaceVariant,
        ),
      ),
      listTileTheme: ListTileThemeData(
        minTileHeight: DesignMetrics.rowMinHeight,
        minVerticalPadding: DesignMetrics.rowPadding,
        contentPadding: const EdgeInsets.symmetric(horizontal: 16),
        titleTextStyle: _systemFont().copyWith(
          color: scheme.onSurface,
          fontSize: DesignMetrics.bodyFont,
          height: 19 / 13,
          fontWeight: FontWeight.w500,
        ),
        subtitleTextStyle: _systemFont().copyWith(
          fontSize: DesignMetrics.captionFont,
          height: 1.45,
          color: scheme.onSurfaceVariant,
        ),
      ),
      textButtonTheme: TextButtonThemeData(
        style: TextButton.styleFrom(
          minimumSize: const Size(0, DesignMetrics.buttonMinHeight),
          visualDensity: VisualDensity.standard,
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
          textStyle: _systemFont().copyWith(
            fontSize: DesignMetrics.bodyFont,
            fontWeight: FontWeight.w500,
            height: 1.3,
            leadingDistribution: TextLeadingDistribution.even,
          ),
          shape: AppButtonStyles._actionShape,
        ).copyWith(side: focusSide, overlayColor: feedback(scheme.primary)),
      ),
      inputDecorationTheme: InputDecorationTheme(
        filled: true,
        fillColor: scheme.surface,
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(DesignMetrics.actionRadius),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(DesignMetrics.actionRadius),
          borderSide: BorderSide(color: scheme.outline),
        ),
      ),
      cardTheme: CardThemeData(
        elevation: 0,
        color: scheme.surface,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(11),
          side: BorderSide(color: scheme.outline),
        ),
      ),
      filledButtonTheme: FilledButtonThemeData(
        style: AppButtonStyles.primary.copyWith(
          side: ring(scheme.onSurface),
          overlayColor:
              feedback(scheme.onPrimary) ??
              AppButtonStyles.primary.overlayColor,
          elevation: WidgetStateProperty.resolveWith(
            (states) => states.contains(WidgetState.disabled) ? 0 : 1,
          ),
          shadowColor: WidgetStatePropertyAll(scheme.shadow),
          backgroundColor: WidgetStateProperty.resolveWith(
            (states) => states.contains(WidgetState.disabled)
                ? scheme.onSurface.withValues(alpha: .12)
                : scheme.primary,
          ),
          foregroundColor: WidgetStateProperty.resolveWith(
            (states) => states.contains(WidgetState.disabled)
                ? scheme.onSurface.withValues(alpha: .38)
                : scheme.onPrimary,
          ),
        ),
      ),
      outlinedButtonTheme: OutlinedButtonThemeData(
        style: AppButtonStyles.secondary.copyWith(
          overlayColor:
              feedback(scheme.primary) ??
              AppButtonStyles.secondary.overlayColor,
          elevation: WidgetStateProperty.resolveWith(
            (states) => states.contains(WidgetState.disabled) ? 0 : 1,
          ),
          shadowColor: WidgetStatePropertyAll(scheme.shadow),
          backgroundColor: WidgetStatePropertyAll(
            scheme.surfaceContainerHighest,
          ),
          foregroundColor: WidgetStateProperty.resolveWith(
            (states) => states.contains(WidgetState.disabled)
                ? scheme.onSurface.withValues(alpha: .38)
                : scheme.onSurface,
          ),
          side: WidgetStateProperty.resolveWith(
            (states) =>
                focusSide?.resolve(states) ??
                BorderSide(
                  color: states.contains(WidgetState.disabled)
                      ? scheme.onSurface.withValues(alpha: .12)
                      : scheme.outline,
                ),
          ),
        ),
      ),
    );
  }
}
