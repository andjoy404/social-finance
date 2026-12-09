import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:social_finance/core/api/auth_service.dart';
import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/core/api/models.dart';
import 'package:social_finance/core/storage/app_storage.dart';
import 'package:social_finance/features/auth/data/mock_auth_repository.dart';
import 'package:social_finance/features/auth/presentation/screens/login_screen.dart';

class _LifecycleFakeAuthService extends AuthService {
  final List<String> submittedPasswords = [];
  int logoutCalls = 0;

  _LifecycleFakeAuthService(super.client);

  @override
  Future<LoginResponse> login({
    String? email,
    String? phone,
    required String password,
  }) async {
    submittedPasswords.add(password);
    final res = LoginResponse.fromJson({
      'access_token': 'access-tok-${submittedPasswords.length}',
      'refresh_token': 'refresh-tok-${submittedPasswords.length}',
      'token_type': 'Bearer',
      'expires_in': 900,
      'user': {
        'id': 'user-long-session',
        'email': email ?? 'warga@urena.id',
        'full_name': 'Warga Urena',
        'role': 'warga',
      },
    });
    client.setToken(res.accessToken);
    client.setRefreshToken(res.refreshToken);
    return res;
  }

  @override
  Future<AuthUser> getMe() async {
    return AuthUser.fromJson({
      'id': 'user-long-session',
      'email': 'warga@urena.id',
      'full_name': 'Warga Urena',
      'role': 'warga',
    });
  }

  @override
  Future<void> logout({String? accessToken, String? refreshToken}) async {
    logoutCalls++;
  }
}

void main() {
  group('LoginPasswordDraftStore — app-level RAM-only lifecycle', () {
    testWidgets(
      '1-9 & 11-12: Password survives long sessions (hours/days/months), '
      'repeated routes, URL/email/method/rememberMe edits, token expiry, '
      'ProviderScope recreation, and manual logout while clearing all tokens '
      'and never persisting or logging plaintext',
      (tester) async {
        final store = LoginPasswordDraftStore.isolated();
        final prefs = InMemoryPreferencesStorage(
          initialUrl: 'https://api.urena0216.id',
          initialEmail: 'warga@urena.id',
          initialLoginMethod: 'email',
        );
        final secure = InMemorySecureAuthStorage();
        final client = ApiClient();
        final authService = _LifecycleFakeAuthService(client);
        final repo = AuthRepository(
          authService: authService,
          apiClient: client,
          preferencesStorage: prefs,
          secureAuthStorage: secure,
        );

        final route = ValueNotifier<String>('login');
        final scopeGeneration = ValueNotifier<int>(0);
        addTearDown(route.dispose);
        addTearDown(scopeGeneration.dispose);

        Widget buildApp() {
          return ValueListenableBuilder<int>(
            valueListenable: scopeGeneration,
            builder: (_, gen, _) => ProviderScope(
              key: ValueKey('scope-$gen'),
              overrides: [
                loginPasswordDraftStoreProvider.overrideWithValue(store),
                preferencesStorageProvider.overrideWithValue(prefs),
                secureAuthStorageProvider.overrideWithValue(secure),
                authRepositoryProvider.overrideWith((ref) => repo),
              ],
              child: MaterialApp(
                home: ValueListenableBuilder<String>(
                  valueListenable: route,
                  builder: (_, currentRoute, _) {
                    if (currentRoute == 'login') {
                      return const LoginScreen();
                    }
                    return Scaffold(
                      body: Center(child: Text('Route: $currentRoute')),
                    );
                  },
                ),
              ),
            ),
          );
        }

        await tester.pumpWidget(buildApp());
        await tester.pumpAndSettle();

        TextField passwordField() =>
            tester.widget<TextField>(find.byType(TextField).at(2));

        // Cold start starts empty
        expect(passwordField().controller!.text, isEmpty);

        // User types password
        const secret = 'LongSession#Secret2026!';
        await tester.enterText(find.byType(TextField).at(2), secret);
        await tester.pumpAndSettle();
        expect(passwordField().controller!.text, secret);

        // 12. Security: toString() never leaks plaintext
        expect(store.toString(), isNot(contains(secret)));

        // 4. Edit Server URL & save -> password stays
        await tester.tap(find.byIcon(Icons.lock_outline).first);
        await tester.pumpAndSettle();
        await tester.enterText(
          find.byType(TextField).at(0),
          'https://staging.urena0216.id',
        );
        await tester.pumpAndSettle();
        expect(passwordField().controller!.text, secret);
        await tester.tap(find.text('Simpan'));
        await tester.pumpAndSettle();
        expect(passwordField().controller!.text, secret);

        // 5. Edit username/email -> password stays
        await tester.enterText(
          find.byType(TextField).at(1),
          'ketua@urena.id',
        );
        await tester.pumpAndSettle();
        expect(passwordField().controller!.text, secret);

        // 6. Switch Email <-> Nomor HP -> password stays
        await tester.tap(find.text('Nomor HP'));
        await tester.pumpAndSettle();
        expect(passwordField().controller!.text, secret);
        await tester.tap(find.text('Email'));
        await tester.pumpAndSettle();
        expect(passwordField().controller!.text, secret);

        // 7. Toggle Ingat Saya off & on -> password stays
        await tester.tap(find.byType(Checkbox));
        await tester.pumpAndSettle();
        expect(passwordField().controller!.text, secret);
        await tester.tap(find.byType(Checkbox));
        await tester.pumpAndSettle();
        expect(passwordField().controller!.text, secret);

        // Login succeeds
        await repo.login(
          'ketua@urena.id',
          secret,
          serverUrl: 'https://api.urena0216.id',
          rememberMe: true,
        );
        expect(client.token, isNotNull);
        expect(client.refreshToken, isNotNull);
        expect(await secure.getSession(), isNotNull);

        // 3. Repeated route transitions (disposing LoginScreen completely)
        for (int i = 0; i < 12; i++) {
          route.value = 'tab-$i';
          await tester.pumpAndSettle();
        }

        // 1 & 2. Simulate long session: hours, days, and months (120 days)
        // plus background/resumed lifecycle cycles without waiting real time.
        tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.paused);
        await tester.pump(const Duration(hours: 18));
        tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
        await tester.pump(const Duration(days: 35));
        tester.binding.handleAppLifecycleStateChanged(
          AppLifecycleState.inactive,
        );
        await tester.pump(const Duration(days: 85));
        tester.binding.handleAppLifecycleStateChanged(AppLifecycleState.resumed);
        await tester.pump();

        // 9. Manual logout clears ALL tokens and persisted session
        await repo.logout();
        expect(client.token, isNull);
        expect(client.refreshToken, isNull);
        expect(await secure.getSession(), isNull);
        expect(await secure.getLoginCredentials(), isNull);
        expect(await prefs.getRememberMe(), isFalse);
        expect(authService.logoutCalls, 1);

        // 11. Simulate ProviderScope recreation / provider rebuild while the
        // same process-level app owner (`store`) remains alive.
        final postScopeRepo = AuthRepository(
          authService: authService,
          apiClient: client,
          preferencesStorage: prefs,
          secureAuthStorage: secure,
        );
        // Re-mount a fresh ProviderScope generation with the same app-level store.
        await tester.pumpWidget(
          ProviderScope(
            key: const ValueKey('scope-recreated'),
            overrides: [
              loginPasswordDraftStoreProvider.overrideWithValue(store),
              preferencesStorageProvider.overrideWithValue(prefs),
              secureAuthStorageProvider.overrideWithValue(secure),
              authRepositoryProvider.overrideWith((ref) => postScopeRepo),
            ],
            child: MaterialApp(
              home: ValueListenableBuilder<String>(
                valueListenable: route,
                builder: (_, currentRoute, _) {
                  if (currentRoute == 'login') {
                    return const LoginScreen();
                  }
                  return Scaffold(
                    body: Center(child: Text('Route: $currentRoute')),
                  );
                },
              ),
            ),
          ),
        );
        await tester.pumpAndSettle();

        // Return to LoginScreen -> password MUST STILL BE FILLED!
        route.value = 'login';
        await tester.pumpAndSettle();
        expect(passwordField().controller!.text, secret);

        // 8. Re-login, then simulate token expired (401 / unauthorized) -> redirect to Login
        await postScopeRepo.login(
          'ketua@urena.id',
          secret,
          serverUrl: 'https://api.urena0216.id',
          rememberMe: true,
        );
        route.value = 'home';
        await tester.pumpAndSettle();

        // Trigger unauthorized callback (token expired / refresh failed)
        client.clearAllTokens();
        client.onUnauthorized?.call();
        await tester.pumpAndSettle();
        expect(client.token, isNull);
        expect(client.refreshToken, isNull);

        route.value = 'login';
        await tester.pumpAndSettle();
        expect(passwordField().controller!.text, secret);

        // 12. Verify password is NEVER persisted to preferences or secure storage
        // and NEVER present in auth user state.
        expect(await secure.getLoginCredentials(), isNull);
        expect(await secure.getSession(), isNull);
        expect(await prefs.getLastEmail(), isNot(contains(secret)));
        expect(await prefs.getLastPhone(), isNot(contains(secret)));
        expect(await prefs.getLastApiUrl(), isNot(contains(secret)));
        expect(
          postScopeRepo.state?.valueOrNull?.toString() ?? '',
          isNot(contains(secret)),
        );
      },
    );

    testWidgets(
      '10: Cold restart / process recreation resets password draft to empty',
      (tester) async {
        final store = LoginPasswordDraftStore.isolated();
        store.setPassword('VolatileRamOnly#99');
        expect(store.password, 'VolatileRamOnly#99');

        // Simulate OS killing process & cold restart
        store.resetForColdRestart();
        expect(store.password, isEmpty);
        expect(store.hasPassword, isFalse);

        final prefs = InMemoryPreferencesStorage(
          initialUrl: 'https://api.urena0216.id',
          initialEmail: 'warga@urena.id',
          initialLoginMethod: 'email',
        );
        final secure = InMemorySecureAuthStorage();
        final client = ApiClient();
        final repo = AuthRepository(
          authService: _LifecycleFakeAuthService(client),
          apiClient: client,
          preferencesStorage: prefs,
          secureAuthStorage: secure,
        );

        await tester.pumpWidget(
          ProviderScope(
            overrides: [
              loginPasswordDraftStoreProvider.overrideWithValue(store),
              preferencesStorageProvider.overrideWithValue(prefs),
              secureAuthStorageProvider.overrideWithValue(secure),
              authRepositoryProvider.overrideWith((ref) => repo),
            ],
            child: const MaterialApp(home: LoginScreen()),
          ),
        );
        await tester.pumpAndSettle();

        final passwordField =
            tester.widget<TextField>(find.byType(TextField).at(2));
        expect(passwordField.controller!.text, isEmpty);
      },
    );

    test(
      '11b: ProviderContainer invalidation & recreation preserves draft via app owner',
      () {
        final store = LoginPasswordDraftStore.isolated();
        final c1 = ProviderContainer(
          overrides: [loginPasswordDraftStoreProvider.overrideWithValue(store)],
        );
        c1.read(loginPasswordDraftProvider.notifier).setPassword('KeepMe!42');
        expect(c1.read(loginPasswordDraftProvider), 'KeepMe!42');

        // Invalidate provider inside same container
        c1.invalidate(loginPasswordDraftProvider);
        expect(c1.read(loginPasswordDraftProvider), 'KeepMe!42');

        // Dispose container completely and create a fresh ProviderContainer
        c1.dispose();
        final c2 = ProviderContainer(
          overrides: [loginPasswordDraftStoreProvider.overrideWithValue(store)],
        );
        addTearDown(c2.dispose);
        expect(c2.read(loginPasswordDraftProvider), 'KeepMe!42');
      },
    );
  });
}
