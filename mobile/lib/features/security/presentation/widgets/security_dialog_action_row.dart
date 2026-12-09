import 'package:flutter/material.dart';

import 'package:social_finance/core/theme/app_spacing.dart';
import 'package:social_finance/core/widgets/app_button.dart';

/// Standard uniform action button row for Security module form dialogs.
/// Uses the app's canonical `AppButton.danger` (`Batal`, left) and
/// `AppButton.primary` (`Simpan`, right) at `AppButtonSize.form` inside a
/// 50/50 `Expanded` Row so both buttons always have identical width, height,
/// padding, and alignment across every Security form.
class SecurityDialogActionRow extends StatelessWidget {
  final VoidCallback? onCancel;
  final VoidCallback? onSubmit;
  final String cancelLabel;
  final String submitLabel;
  final bool isSubmitting;
  final Key? cancelKey;
  final Key? submitKey;

  const SecurityDialogActionRow({
    super.key,
    required this.onCancel,
    required this.onSubmit,
    this.cancelLabel = 'Batal',
    this.submitLabel = 'Simpan',
    this.isSubmitting = false,
    this.cancelKey,
    this.submitKey,
  });

  @override
  Widget build(BuildContext context) {
    return Row(
      children: [
        Expanded(
          child: AppButton.danger(
            buttonKey: cancelKey,
            text: cancelLabel,
            size: AppButtonSize.form,
            fullWidth: true,
            onPressed: isSubmitting ? null : onCancel,
          ),
        ),
        const SizedBox(width: AppSpacing.md),
        Expanded(
          child: AppButton.primary(
            buttonKey: submitKey,
            text: submitLabel,
            size: AppButtonSize.form,
            fullWidth: true,
            isLoading: isSubmitting,
            onPressed: isSubmitting ? null : onSubmit,
          ),
        ),
      ],
    );
  }
}
