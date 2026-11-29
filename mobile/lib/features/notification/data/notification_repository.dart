import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:social_finance/core/api/client.dart';
import 'package:social_finance/core/errors/app_errors.dart';
import 'models/notification_models.dart';
import 'notification_api_client.dart';

class NotificationRepository {
  final NotificationApiClient apiClient;

  NotificationRepository({required this.apiClient});

  Future<List<SystemNotificationType>> fetchSystemTypes() async {
    try {
      return await apiClient.getSystemTypes();
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<List<NotificationTemplate>> fetchTemplates() async {
    try {
      return await apiClient.getTemplates();
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<NotificationTemplate> createTemplate({
    required String eventType,
    required String name,
    required String title,
    required String body,
    String? imageUrl,
  }) async {
    try {
      return await apiClient.createTemplate(
        eventType: eventType,
        name: name,
        title: title,
        body: body,
        imageUrl: imageUrl,
      );
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<NotificationTemplate> updateTemplate({
    required String id,
    required String name,
    required String title,
    required String body,
    String? imageUrl,
  }) async {
    try {
      return await apiClient.updateTemplate(
        id: id,
        name: name,
        title: title,
        body: body,
        imageUrl: imageUrl,
      );
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<void> sendManualPush({
    required String title,
    required String body,
    String? imageUrl,
    String? deepLink,
  }) async {
    try {
      await apiClient.sendManualPush(
        title: title,
        body: body,
        imageUrl: imageUrl,
        deepLink: deepLink,
      );
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<void> sendManualPushRTPerangkat({
    required String title,
    required String body,
    String? imageUrl,
    String? deepLink,
  }) async {
    try {
      await apiClient.sendManualPushRTPerangkat(
        title: title,
        body: body,
        imageUrl: imageUrl,
        deepLink: deepLink,
      );
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<int> sendTestPush({
    required String eventType,
    required String title,
    required String body,
    String? imageUrl,
  }) async {
    try {
      return await apiClient.sendTestPush(
        eventType: eventType,
        title: title,
        body: body,
        imageUrl: imageUrl,
      );
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<NotificationTemplate> toggleTemplateActive(String id) async {
    try {
      return await apiClient.toggleTemplateActive(id);
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<void> deleteTemplate(String id) async {
    try {
      await apiClient.deleteTemplate(id);
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<String> uploadImage({
    required String eventType,
    required List<int> bytes,
    required String filename,
  }) async {
    try {
      return await apiClient.uploadImage(
        eventType: eventType,
        bytes: bytes,
        filename: filename,
      );
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<NotificationLogsResponse> fetchLogs({
    int page = 1,
    int perPage = 20,
    String? eventType,
    String? status,
  }) async {
    try {
      return await apiClient.getLogs(
        page: page,
        perPage: perPage,
        eventType: eventType,
        status: status,
      );
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<NotificationLogsResponse> fetchManagementHistory({
    required String category,
    int page = 1,
    int perPage = 50,
  }) async {
    try {
      return await apiClient.getManagementHistory(
        category: category,
        page: page,
        perPage: perPage,
      );
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<void> markAsRead(String id) async {
    try {
      await apiClient.markAsRead(id);
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<int> markAllAsRead() async {
    try {
      return await apiClient.markAllAsRead();
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<int> fetchUnreadCount() async {
    try {
      return await apiClient.getUnreadCount();
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<NotificationLogEntry> fetchNotificationDetail(String id) async {
    try {
      return await apiClient.getNotificationDetail(id);
    } catch (e) {
      throw _handleError(e);
    }
  }

  // ===== Schedule management =====

  Future<List<NotificationSchedule>> fetchSchedules({
    String? eventType,
    bool? isActive,
  }) async {
    try {
      return await apiClient.getSchedules(
        eventType: eventType,
        isActive: isActive,
      );
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<NotificationSchedule> fetchSchedule(String id) async {
    try {
      return await apiClient.getSchedule(id);
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<NotificationSchedule> createSchedule(
    CreateNotificationScheduleInput input,
  ) async {
    try {
      return await apiClient.createSchedule(input);
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<NotificationSchedule> updateSchedule(
    String id,
    UpdateNotificationScheduleInput input,
  ) async {
    try {
      return await apiClient.updateSchedule(id, input);
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<void> deleteSchedule(String id) async {
    try {
      await apiClient.deleteSchedule(id);
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<NotificationSchedule> toggleScheduleActive(String id) async {
    try {
      return await apiClient.toggleScheduleActive(id);
    } catch (e) {
      throw _handleError(e);
    }
  }

  /// GET /api/v1/notifications/waste-truck/template
  Future<WasteTruckTemplate> fetchWasteTruckTemplate() async {
    try {
      return await apiClient.getWasteTruckTemplate();
    } catch (e) {
      throw _handleError(e);
    }
  }

  Future<WasteTruckDispatchHistoryResponse> fetchWasteTruckHistory({
    int page = 1,
    int perPage = 20,
  }) async {
    try {
      return await apiClient.getWasteTruckHistory(page: page, perPage: perPage);
    } catch (e) {
      throw _handleError(e);
    }
  }

  /// POST /api/v1/notifications/waste-truck
  Future<void> sendWasteTruck({
    required String message,
    String? imageUrl,
  }) async {
    try {
      await apiClient.sendWasteTruck(message: message, imageUrl: imageUrl);
    } catch (e) {
      throw _handleError(e);
    }
  }

  /// POST /api/v1/notifications/waste-truck/upload-image
  Future<String> uploadWasteTruckImage({
    required List<int> bytes,
    required String filename,
    required String eventType,
  }) async {
    try {
      return await apiClient.uploadWasteTruckImage(
        bytes: bytes,
        filename: filename,
        eventType: eventType,
      );
    } catch (e) {
      throw _handleError(e);
    }
  }

  Object _handleError(dynamic error) {
    if (error is ServerException) return error;
    if (error is AppWithMessageError) return error;
    if (error is DioException) {
      final status = error.response?.statusCode;
      final body = error.response?.data;
      if (body is Map && body['error'] is Map) {
        final msg = body['error']['message'] as String?;
        if (msg != null && msg.isNotEmpty) {
          return ServerException(statusCode: status ?? 400, message: msg);
        }
      }
      return ServerException(
        statusCode: status ?? 500,
        message:
            'Gagal memproses permintaan notifikasi (${status ?? "koneksi"}).',
      );
    }
    return ServerException(message: 'Terjadi kesalahan tidak terduga.');
  }
}

final notificationApiClientProvider = Provider<NotificationApiClient>((ref) {
  final client = ref.watch(apiClientProvider);
  return NotificationApiClient(dio: client.dio);
});

final notificationRepositoryProvider = Provider<NotificationRepository>((ref) {
  final apiClient = ref.watch(notificationApiClientProvider);
  return NotificationRepository(apiClient: apiClient);
});

final notificationSystemTypesProvider =
    FutureProvider.autoDispose<List<SystemNotificationType>>((ref) async {
      final repo = ref.watch(notificationRepositoryProvider);
      return repo.fetchSystemTypes();
    });

final notificationTemplatesProvider =
    FutureProvider.autoDispose<List<NotificationTemplate>>((ref) async {
      final repo = ref.watch(notificationRepositoryProvider);
      return repo.fetchTemplates();
    });

final notificationSchedulesProvider =
    FutureProvider.autoDispose<List<NotificationSchedule>>((ref) async {
      final repo = ref.watch(notificationRepositoryProvider);
      return repo.fetchSchedules();
    });

class NotificationUnreadCountNotifier extends StateNotifier<int> {
  final NotificationRepository _repo;

  NotificationUnreadCountNotifier(this._repo) : super(0) {
    refresh();
  }

  Future<void> refresh() async {
    try {
      final count = await _repo.fetchUnreadCount();
      state = count;
    } catch (_) {
      // Ignore network errors or unauthenticated errors
    }
  }

  void decrement() {
    if (state > 0) state = state - 1;
  }

  void clear() {
    state = 0;
  }
}

final notificationUnreadCountProvider =
    StateNotifierProvider<NotificationUnreadCountNotifier, int>((ref) {
  final repo = ref.watch(notificationRepositoryProvider);
  return NotificationUnreadCountNotifier(repo);
});
