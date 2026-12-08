import 'package:flutter_test/flutter_test.dart';
import 'package:social_finance/core/utils/permissions.dart';

void main() {
  group('canAccessBackup', () {
    test('allows SuperAdmin', () {
      expect(canAccessBackup({'role': 'super_admin'}), isTrue);
    });

    test('allows a user with either Backup read permission', () {
      expect(
        canAccessBackup({
          'role': 'pengurus',
          'effective_permissions': ['backup.archive.read'],
        }),
        isTrue,
      );
      expect(
        canAccessBackup({
          'role': 'pengurus',
          'effective_permissions': ['backup.overview.read'],
        }),
        isTrue,
      );
    });

    test(
      'does not infer Backup access from an unrelated organization role',
      () {
        expect(
          canAccessBackup({
            'role': 'pengurus',
            'jabatan': 'ketua',
            'effective_permissions': ['finance.read', 'resident.read'],
          }),
          isFalse,
        );
      },
    );
  });
}
