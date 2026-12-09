import 'package:flutter/foundation.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

/// Application-process-level, strictly RAM-only owner for the Login screen's
/// password draft.
///
/// Lifecycle & Security Guarantees:
/// 1. Owned at the Dart VM / application process level — NOT bound to
///    `LoginScreen` widget state, authenticated session state, or any single
///    Riverpod `ProviderScope` container lifecycle.
/// 2. Has NO expiration timer, NO inactivity timeout, NO route-count limit,
///    and NO dependency on login/logout duration. As long as the same OS app
///    process remains alive, the draft survives arbitrary session durations
///    (hours, days, months), route transitions, token expirations, manual
///    logouts, server URL edits, identifier edits, login-method switches,
///    "Ingat Saya" toggles, and Riverpod `ProviderScope` rebuilds.
/// 3. Strictly volatile RAM-only: NEVER written to SharedPreferences,
///    FlutterSecureStorage, SQLite, files, analytics, crash reports, or logs.
/// 4. On true OS process termination / cold restart, volatile RAM is reclaimed
///    by the OS and the draft starts empty (`''`).
class LoginPasswordDraftStore extends ChangeNotifier {
  LoginPasswordDraftStore._();

  /// Creates an isolated instance for unit/widget tests that should not share
  /// process-global state across test cases.
  @visibleForTesting
  LoginPasswordDraftStore.isolated();

  /// Process-level singleton owner.
  static final LoginPasswordDraftStore instance = LoginPasswordDraftStore._();

  String _password = '';

  String get password => _password;

  bool get hasPassword => _password.isNotEmpty;

  /// Updates the in-memory password draft without logging or persisting it.
  void setPassword(String value) {
    if (_password == value) return;
    _password = value;
    notifyListeners();
  }

  /// Explicitly clears the in-memory password draft (e.g., when the user clears
  /// the input field or completes a password reset flow).
  void clear() {
    setPassword('');
  }

  /// Simulates OS process termination / cold restart in tests.
  @visibleForTesting
  void resetForColdRestart() {
    _password = '';
    notifyListeners();
  }

  /// Never expose password contents in logs, error dumps, or crash reports.
  @override
  String toString() => 'LoginPasswordDraftStore(hasPassword: $hasPassword)';
}

/// Riverpod notifier synchronized with [LoginPasswordDraftStore] so existing
/// consumers of `loginPasswordDraftProvider` stay compatible while delegating
/// ownership to the process-level RAM store.
class LoginPasswordDraftNotifier extends StateNotifier<String> {
  final LoginPasswordDraftStore _store;

  LoginPasswordDraftNotifier(this._store) : super(_store.password) {
    _store.addListener(_onStoreChanged);
  }

  void _onStoreChanged() {
    if (mounted && state != _store.password) {
      super.state = _store.password;
    }
  }

  @override
  set state(String value) {
    _store.setPassword(value);
    if (mounted && super.state != value) {
      super.state = value;
    }
  }

  void setPassword(String value) {
    state = value;
  }

  void clear() {
    _store.clear();
  }

  @override
  void dispose() {
    _store.removeListener(_onStoreChanged);
    super.dispose();
  }
}

/// Process-level owner provider. Override with `LoginPasswordDraftStore.isolated()`
/// in tests when verifying cold-start or multi-test isolation.
final loginPasswordDraftStoreProvider = Provider<LoginPasswordDraftStore>(
  (ref) => LoginPasswordDraftStore.instance,
);

/// Backward-compatible Riverpod provider backed by [loginPasswordDraftStoreProvider].
/// Even if a `ProviderScope` is disposed and recreated within the same process,
/// the new notifier immediately hydrates from the process-level RAM store.
final loginPasswordDraftProvider =
    StateNotifierProvider<LoginPasswordDraftNotifier, String>(
  (ref) => LoginPasswordDraftNotifier(
    ref.watch(loginPasswordDraftStoreProvider),
  ),
);
