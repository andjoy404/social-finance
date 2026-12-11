import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:dio/dio.dart';

import '../../../core/api/client.dart';
import '../../../core/api/config.dart';
import '../../../core/errors/app_errors.dart';
import 'api_warga_models.dart';

class CreatedHouseholdResult {
  final String householdId;
  final String? headResidentId;

  const CreatedHouseholdResult({
    required this.householdId,
    this.headResidentId,
  });
}

class WargaRepository {
  final ApiClient client;

  WargaRepository({required this.client});

  // ── Household ───────────────────────────────────────────────────────

  Future<CreatedHouseholdResult> createHouseholdWithResult({
    required CreateHouseholdRequest request,
    String? rtId,
  }) async {
    final body = request.toJson();
    if (rtId != null && rtId.isNotEmpty) {
      body['rt_id'] = rtId;
    }

    final response = await client.dio.post(
      '/api/v1/households',
      data: body,
    );

    final data = response.data;
    if (data is! Map) {
      throw const FormatException('Expected JSON object in household creation response');
    }

    final id = data['id'] as String?;
    if (id == null || id.isEmpty) {
      throw const FormatException('Response missing household id');
    }
    final headResident = data['head_resident'];
    final headResidentId = headResident is Map
        ? (headResident['id'] as String?)
        : null;
    return CreatedHouseholdResult(
      householdId: id,
      headResidentId:
          (headResidentId != null && headResidentId.isNotEmpty)
              ? headResidentId
              : null,
    );
  }

  Future<String> createHousehold({
    required CreateHouseholdRequest request,
    String? rtId,
  }) async {
    final result = await createHouseholdWithResult(
      request: request,
      rtId: rtId,
    );
    return result.householdId;
  }

  Future<void> updateHousehold(String id, {required UpdateHouseholdRequest request}) async {
    final body = request.toJson();
    if (body.isEmpty) {
      return; // Nothing to update
    }

    await client.dio.patch(
      '/api/v1/households/$id',
      data: body,
    );
  }

  // ── Special Resident ────────────────────────────────────────────────

  Future<String> createSpecialResident({
    required CreateSpecialResidentRequest request,
    String? rtId,
  }) async {
    final body = request.toJson();
    if (rtId != null && rtId.isNotEmpty) {
      body['rt_id'] = rtId;
    }

    final response = await client.dio.post(
      '/api/v1/residents/special',
      data: body,
    );

    final data = response.data;
    if (data is! Map) {
      throw const FormatException('Expected JSON object in special resident creation response');
    }

    final id = data['id'] as String?;
    if (id == null || id.isEmpty) {
      throw const FormatException('Response missing special resident id');
    }
    return id;
  }

  Future<void> updateSpecialResident(
    String id, {
    required UpdateSpecialResidentRequest request,
  }) async {
    final body = request.toJson();
    if (body.isEmpty) {
      return; // Nothing to update
    }

    await client.dio.patch(
      '/api/v1/residents/special/$id',
      data: body,
    );
  }

  /// Update a regular resident (resident-level fields only).
  /// Use this for residents without jabatan (non-special residents).
  Future<void> updateResident(
    String id, {
    required UpdateResidentRequest request,
  }) async {
    final body = request.toJson();
    if (body.isEmpty) {
      return; // Nothing to update
    }

    await client.dio.patch(
      '/api/v1/residents/$id',
      data: body,
    );
  }

  // ── RT (for superadmin) ─────────────────────────────────────────────

  Future<List<Map<String, dynamic>>> fetchRts({
    int page = 1,
    int pageSize = 100,
  }) async {
    final allRts = <Map<String, dynamic>>[];
    int currentPage = 1;
    int totalPages = 1;

    do {
      final response = await client.dio.get(
        '/api/v1/rts',
        queryParameters: {
          'page': currentPage.toString(),
          'page_size': pageSize.toString(),
        },
      );

      final data = response.data;
      if (data is Map) {
        final rawList = data['data'];
        if (rawList is List) {
          for (final item in rawList) {
            if (item is Map) {
              allRts.add(item.cast<String, dynamic>());
            }
          }
        }

        final pag = data['pagination'] as Map<String, dynamic>?;
        totalPages = (pag?['total_pages'] as num?)?.toInt() ?? 1;
      }

      currentPage++;
    } while (currentPage <= totalPages);

    return allRts;
  }

  // ── Error Mapping ───────────────────────────────────────────────────

  Future<PaginatedResponse<BackendResident>> fetchResidents({
    int page = 1,
    int pageSize = 100,
    String? search,
  }) async {
    final queries = <String, dynamic>{
      'page': page.toString(),
      'page_size': pageSize.toString(),
    };
    if (search != null && search.trim().isNotEmpty) {
      queries['search'] = search.trim();
    }

    final response = await client.dio.get(
      '/api/v1/residents',
      queryParameters: queries,
    );

    final data = response.data;
    if (data is! Map) {
      throw const FormatException('Expected JSON object in residents response');
    }

    final rawList = data['data'];
    final items = <BackendResident>[];

    if (rawList is List) {
      for (final item in rawList) {
        if (item is Map) {
          final parsed = BackendResident.fromJson(item.cast<String, dynamic>());
          items.add(parsed);
        }
      }
    }

    final pag = data['pagination'] as Map<String, dynamic>?;
    return PaginatedResponse<BackendResident>(
      data: items,
      pagination: PaginationInfo(
        page: (pag?['page'] as num?)?.toInt() ?? page,
        pageSize: (pag?['page_size'] as num?)?.toInt() ?? pageSize,
        total: (pag?['total'] as num?)?.toInt() ?? items.length,
        totalPages: (pag?['total_pages'] as num?)?.toInt() ?? 1,
      ),
    );
  }

  Future<Map<String, BackendHousehold>> fetchHouseholds({
    int page = 1,
    int pageSize = 100,
  }) async {
    final allHouseholds = <BackendHousehold>[];
    int currentPage = 1;
    int totalPages = 1;

    do {
      final response = await client.dio.get(
        '/api/v1/households',
        queryParameters: {
          'page': currentPage.toString(),
          'page_size': pageSize.toString(),
        },
      );

      final data = response.data;
      if (data is Map) {
        final rawList = data['data'];
        if (rawList is List) {
          for (final item in rawList) {
            if (item is Map) {
              allHouseholds.add(
                BackendHousehold.fromJson(item.cast<String, dynamic>()),
              );
            }
          }
        }

        final pag = data['pagination'] as Map<String, dynamic>?;
        totalPages = (pag?['total_pages'] as num?)?.toInt() ?? 1;
      }

      currentPage++;
    } while (currentPage <= totalPages);

    final result = <String, BackendHousehold>{};
    for (final hh in allHouseholds) {
      result[hh.id] = hh;
    }

    return result;
  }

  Future<BackendResident> fetchResidentById(String id) async {
    final response = await client.dio.get(
      '/api/v1/residents/$id',
    );

    final data = response.data;
    if (data is! Map) {
      throw const FormatException('Expected JSON object in resident response');
    }

    return BackendResident.fromJson(data.cast<String, dynamic>());
  }

  Future<PaginatedResponse<MappedResident>> fetchResidentsWithHouseholds({
    int page = 1,
    int pageSize = 100,
    String? search,
  }) async {
    final allResidents = <BackendResident>[];
    int currentPage = 1;
    int totalPages = 1;

    do {
      final result = await fetchResidents(
        page: currentPage,
        pageSize: pageSize,
        search: search,
      );
      allResidents.addAll(result.data);
      totalPages = result.pagination.totalPages;
      currentPage++;
    } while (currentPage <= totalPages);

    final households = await fetchHouseholds();

    final mapped = allResidents.map((r) {
      final hh = households[r.householdId ?? ''];
      return MappedResident.fromBackend(r, hh);
    }).toList();

    return PaginatedResponse<MappedResident>(
      data: mapped,
      pagination: PaginationInfo(
        page: page,
        pageSize: pageSize,
        total: allResidents.length,
        totalPages: totalPages,
      ),
    );
  }

  Future<Map<String, dynamic>> generateResetPasswordCode(String residentId) async {
    try {
      final response = await client.dio.post(
        '/api/v1/residents/$residentId/reset-password-code',
      );
      final data = response.data;
      if (data is! Map) {
        throw const FormatException('Expected JSON object in reset password code response');
      }
      return Map<String, dynamic>.from(data);
    } catch (e) {
      throw mapDioError(e);
    }
  }

  ServerException mapDioError(dynamic error) {
    if (error is ServerException) return error;

    if (error is DioException) {
      final status = error.response?.statusCode;
      if (status == 401) {
        return ServerException(
          statusCode: 401,
          message: 'Sesi Anda telah berakhir. Silakan login kembali.',
        );
      } else if (status == 403) {
        return ServerException(
          statusCode: 403,
          message: 'Anda tidak memiliki akses untuk melihat data warga.',
        );
      } else if (status != null && status >= 500) {
        return ServerException(
          statusCode: status,
          message: 'Terjadi kesalahan pada server. Silakan coba lagi nanti.',
        );
      } else {
        return ServerException(
          statusCode: status,
          message: 'Permintaan gagal diproses (${status ?? "unknown"}).',
        );
      }
    }

    if (error is FormatException) {
      return ServerException(
        message: 'Format respons dari server tidak sesuai.',
      );
    }

    if (error is ApiConfigException) {
      return ServerException(message: error.message);
    }

    return ServerException(message: 'Terjadi kesalahan yang tidak diketahui.');
  }
}

final wargaRepositoryProvider = Provider<WargaRepository>((ref) {
  final client = ref.watch(apiClientProvider);
  return WargaRepository(client: client);
});
