import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/core/api/auth_service.dart';
import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/core/api/models.dart';
import 'package:social_finance/core/storage/app_storage.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/auth/presentation/screens/login_screen.dart';

class _FakeAuthService extends AuthService {
  final List<String> submittedPasswords = [];

  _FakeAuthService(super.client);

  @override
  Future<LoginResponse> login({
    String? email,
    String? phone,
    required String password,
  }) async {
    submittedPasswords.add(password);
    final res = LoginResponse.fromJson({
      'access_token': 'access-token-${submittedPasswords.length}',
      'refresh_token': 'refresh-token-${submittedPasswords.length}',
      'token_type': 'Bearer',
      'expires_in': 900,
      'user': {
        'id': 'user-1',
        'email': email ?? 'keamanan@example.com',
        'full_name': 'Petugas Keamanan',
        'role': 'pengurus',
      },
    });
    client.setToken(res.accessToken);
    client.setRefreshToken(res.refreshToken);
    return res;
  }

  @override
  Future<AuthUser> getMe() async {
    return AuthUser.fromJson({
      'id': 'user-1',
      'email': 'petugas.baru@example.com',
      'full_name': 'Petugas Keamanan',
      'role': 'pengurus',
    });
  }

  @override
  Future<void> logout({String? accessToken, String? refreshToken}) async {}
}

void main() {
  testWidgets(
    'Password input is preserved across URL edit/save, username edit, method switch, rememberMe toggle, route navigation, and manual logout (clearing tokens), and can re-login without retyping without ever persisting plaintext',
    (tester) async {
      final prefs = InMemoryPreferencesStorage(
        initialUrl: 'https://api.urena0216.id',
        initialEmail: 'keamanan@example.com',
        initialLoginMethod: 'email',
      );
      final secure = InMemorySecureAuthStorage();
      final client = ApiClient();
      final authService = _FakeAuthService(client);
      final repo = AuthRepository(
        authService: authService,
        apiClient: client,
        preferencesStorage: prefs,
        secureAuthStorage: secure,
      );

      final activePage = ValueNotifier<String>('login');
      addTearDown(activePage.dispose);

      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            preferencesStorageProvider.overrideWithValue(prefs),
            secureAuthStorageProvider.overrideWithValue(secure),
            authRepositoryProvider.overrideWith((ref) => repo),
          ],
          child: MaterialApp(
            home: ValueListenableBuilder<String>(
              valueListenable: activePage,
              builder: (context, page, _) {
                if (page == 'login') return const LoginScreen();
                if (page == 'other') {
                  return const Scaffold(body: Center(child: Text('Other Page')));
                }
                return const Scaffold(
                  body: Center(child: Text('Authenticated')),
                );
              },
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

      // 6. Toggle Ingat saya OFF & ON -> password remains filled
      await tester.tap(find.byType(Checkbox));
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, 'MySecretPass!123');
      await tester.tap(find.byType(Checkbox));
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, 'MySecretPass!123');

      // 7. Navigate to another page and back to LoginScreen -> password remains filled
      activePage.value = 'other';
      await tester.pumpAndSettle();
      expect(find.text('Other Page'), findsOneWidget);
      activePage.value = 'login';
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, 'MySecretPass!123');

      // 8. Real login -> verify tokens set -> dispose LoginScreen -> manual logout
      await repo.login(
        'petugas.baru@example.com',
        passwordField().controller!.text,
        serverUrl: 'https://staging.urena0216.id',
        rememberMe: true,
      );
      expect(client.token, 'access-token-1');
      expect(client.refreshToken, 'refresh-token-1');
      expect(await secure.getSession(), isNotNull);

      activePage.value = 'authenticated';
      await tester.pumpAndSettle();
      expect(find.text('Authenticated'), findsOneWidget);

      await repo.logout();
      expect(client.token, isNull);
      expect(client.refreshToken, isNull);
      expect(await secure.getSession(), isNull);
      expect(await secure.getLoginCredentials(), isNull);

      // Return to LoginScreen -> password is STILL preserved & usable for re-login
      activePage.value = 'login';
      await tester.pumpAndSettle();
      expect(passwordField().controller!.text, 'MySecretPass!123');

      await repo.login(
        'petugas.baru@example.com',
        passwordField().controller!.text,
        serverUrl: 'https://staging.urena0216.id',
        rememberMe: false,
      );
      expect(authService.submittedPasswords, [
        'MySecretPass!123',
        'MySecretPass!123',
      ]);
      await repo.logout();
      expect(client.token, isNull);
      expect(client.refreshToken, isNull);
      expect(await secure.getSession(), isNull);

      // 9. Verify NO plaintext password was ever persisted to storage
      expect(await secure.getLoginCredentials(), isNull);

      // 10. Simulate true cold app restart: dispose entire ProviderScope and
      //     mount a brand-new ProviderScope reusing the SAME persistent prefs & secure storage
      await tester.pumpWidget(const SizedBox.shrink());
      await tester.pumpAndSettle();

      // Simulate OS process death / cold restart by resetting the volatile
      // process-level RAM store before mounting a fresh ProviderScope.
      LoginPasswordDraftStore.instance.resetForColdRestart();

      final restartedClient = ApiClient();
      final restartedRepo = AuthRepository(
        authService: _FakeAuthService(restartedClient),
        apiClient: restartedClient,
        preferencesStorage: prefs,
        secureAuthStorage: secure,
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            preferencesStorageProvider.overrideWithValue(prefs),
            secureAuthStorageProvider.overrideWithValue(secure),
            authRepositoryProvider.overrideWith((ref) => restartedRepo),
          ],
          child: const MaterialApp(home: LoginScreen()),
        ),
      );
      await tester.pumpAndSettle();

      final pwAfterColdRestart =
          tester.widget<TextField>(find.byType(TextField).at(2));
      expect(pwAfterColdRestart.controller!.text, isEmpty);
      expect(await secure.getLoginCredentials(), isNull);
    },
  );
}
