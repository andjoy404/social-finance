import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/core/api/auth_service.dart';
import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/core/storage/app_storage.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/auth/presentation/screens/login_screen.dart';

class _NoopAuthService extends AuthService {
  _NoopAuthService(super.client);

  @override
  Future<void> logout({String? accessToken, String? refreshToken}) async {}
}

void main() {
  testWidgets(
    'Password input is preserved across URL edit/save, username edit, method switch, rememberMe toggle, and manual logout, and clears when user deletes it without ever persisting plaintext',
    (tester) async {
      final prefs = InMemoryPreferencesStorage(
        initialUrl: 'https://api.urena0216.id',
        initialEmail: 'keamanan@example.com',
        initialLoginMethod: 'email',
      );
      final secure = InMemorySecureAuthStorage();
      final client = ApiClient();
      final repo = AuthRepository(
        authService: _NoopAuthService(client),
        apiClient: client,
        preferencesStorage: prefs,
        secureAuthStorage: secure,
      );

      final showLogin = ValueNotifier<bool>(true);
      addTearDown(showLogin.dispose);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            preferencesStorageProvider.overrideWithValue(prefs),
            secureAuthStorageProvider.overrideWithValue(secure),
            authRepositoryProvider.overrideWith((ref) => repo),
          ],
          child: MaterialApp(
            home: ValueListenableBuilder<bool>(
              valueListenable: showLogin,
              builder: (context, isLogin, _) => isLogin
                  ? const LoginScreen()
                  : const Scaffold(body: Center(child: Text('Authenticated'))),
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();

      // 1. Cold start: password field is empty
      TextField passwordField() =>
          tester.widget<TextField>(find.byType(TextField).at(2));
      expect(passwordField().controller!.text, isEmpty);

      // 2. Enter password
      await tester.enterText(find.byType(TextField).at(2), 'MySecretPass!123');
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, 'MySecretPass!123');

      // 3. Edit username/email -> password remains filled
      await tester.enterText(
        find.byType(TextField).at(1),
        'petugas.baru@example.com',
      );
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, 'MySecretPass!123');

      // 4. Unlock & edit server URL, then save -> password remains filled
      await tester.tap(find.byIcon(Icons.lock_outline).first);
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byType(TextField).at(0),
        'https://staging.urena0216.id',
      );
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, 'MySecretPass!123');

      await tester.tap(find.text('Simpan'));
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, 'MySecretPass!123');

      // 5. Switch Email <-> Nomor HP -> password remains filled
      await tester.tap(find.text('Nomor HP'));
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, 'MySecretPass!123');
      await tester.tap(find.text('Email'));
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, 'MySecretPass!123');

      // 6. Toggle Ingat saya -> password remains filled
      await tester.tap(find.byType(Checkbox));
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, 'MySecretPass!123');

      // 7. Simulate Login -> Authenticated screen (LoginScreen disposed) ->
      //    Manual Logout (Profil -> Keluar) -> LoginScreen remounted
      showLogin.value = false;
      await tester.pumpAndSettle();
      expect(find.text('Authenticated'), findsOneWidget);

      await repo.logout();
      expect(await secure.getSession(), isNull);

      showLogin.value = true;
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, 'MySecretPass!123');

      // 8. Verify NO plaintext password was ever persisted to storage
      expect(await secure.getLoginCredentials(), isNull);
      expect(await secure.getSession(), isNull);

      // 9. User manually deletes password -> becomes empty and stays empty
      await tester.enterText(find.byType(TextField).at(2), '');
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, isEmpty);

      showLogin.value = false;
      await tester.pumpAndSettle();
      showLogin.value = true;
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, isEmpty);
    },
  );

  testWidgets(
    'Cold app restart (fresh ProviderScope) starts with empty password (in-memory only, never persisted)',
    (tester) async {
      final prefs = InMemoryPreferencesStorage(
        initialUrl: 'https://api.urena0216.id',
        initialEmail: 'keamanan@example.com',
        initialLoginMethod: 'email',
      );
      final secure = InMemorySecureAuthStorage();
      final client = ApiClient();
      final repo = AuthRepository(
        authService: AuthService(client),
        apiClient: client,
        preferencesStorage: prefs,
        secureAuthStorage: secure,
      );

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            preferencesStorageProvider.overrideWithValue(prefs),
            secureAuthStorageProvider.overrideWithValue(secure),
            authRepositoryProvider.overrideWith((ref) => repo),
          ],
          child: const MaterialApp(home: LoginScreen()),
        ),
      );
      await tester.pumpAndSettle();

      final pwField = tester.widget<TextField>(find.byType(TextField).at(2));
      expect(pwField.controller!.text, isEmpty);
      expect(await secure.getLoginCredentials(), isNull);
    },
  );
}
