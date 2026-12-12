import 'package:sidravia_gui/shared/theme/design_metrics.dart';
import 'package:sidravia_gui/shared/theme/app_theme.dart';
import 'package:flutter/material.dart';

/// Shared compact search control for local, already loaded information.
class DesignSearchField extends StatelessWidget {
  const DesignSearchField({
    super.key,
    required this.controller,
    required this.hint,
    required this.onChanged,
  });
  final TextEditingController controller;
  final String hint;
  final ValueChanged<String> onChanged;

  @override
  Widget build(BuildContext context) {
    final minimumHeight = DesignMetrics.actionTargetSize(
      Theme.of(context).platform,
    );
    return Material(
      color: Colors.transparent,
      child: ListenableBuilder(
        listenable: controller,
        builder: (context, _) => TextField(
          controller: controller,
          onChanged: onChanged,
          style: const TextStyle(fontSize: 12, height: 1.45),
          decoration: InputDecoration(
            hintText: hint,
            hintStyle: TextStyle(
              color: Theme.of(context).colorScheme.onSurfaceVariant,
            ),
            fillColor: Theme.of(context).colorScheme.surfaceContainerLow,
            isDense: true,
            contentPadding: const EdgeInsets.symmetric(
              horizontal: DesignMetrics.textFieldInset,
              vertical: 11,
            ),
            prefixIcon: const Padding(
              padding: EdgeInsetsDirectional.only(
                start: DesignMetrics.textFieldInset,
                end: 7,
              ),
              child: Icon(Icons.search, size: 18),
            ),
            prefixIconConstraints: BoxConstraints(
              minWidth: 0,
              minHeight: minimumHeight,
            ),
            constraints: BoxConstraints(minHeight: minimumHeight),
            suffixIconConstraints: BoxConstraints(
              minWidth: minimumHeight,
              minHeight: minimumHeight,
            ),
            suffixIcon: controller.text.isEmpty
                ? null
                : Padding(
                    padding: const EdgeInsetsDirectional.only(
                      end:
                          DesignMetrics.textFieldInset -
                          AppButtonStyles.inlineActionHorizontalPadding,
                    ),
                    child: Tooltip(
                      message: '清空搜索内容',
                      child: TextButton(
                        style: AppButtonStyles.inlineAction(context).copyWith(
                          minimumSize: WidgetStatePropertyAll(
                            Size(0, minimumHeight),
                          ),
                        ),
                        onPressed: () {
                          controller.clear();
                          onChanged('');
                        },
                        child: const Text('清空'),
                      ),
                    ),
                  ),
          ),
        ),
      ),
    );
  }
}
