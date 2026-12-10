import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:kadrbox/data/services/catalog_client.dart';

// End-to-end shape check: a loopback server speaking exactly the fixtures of
// contracts/stub (the reference catalog plugin), driven through the real
// CatalogClient the app uses. The Python conformance checker
// (scripts/check_catalog_plugin.py) verifies the same contract from the
// outside; this test verifies the client half — that what a conforming
// plugin sends is what the client reads, field for field.

const _movieId = 'example-provider:example-feature';
const _showId = 'example-provider:example-show';

Map<String, Object?> _item(String id, String kind, String title) => {
  'id': id,
  'segment': 'example-provider',
  'provider': 'example-provider',
  'kind': kind,
  'title': title,
  'original_title': title,
  'year': 2021,
  'rating': 7.8,
  'genres': ['drama'],
  'description': 'Synthetic example record. Not a real title.',
  'poster_url': 'https://cdn.example/posters/x.jpg',
  'backdrop_url': 'https://cdn.example/backdrops/x.jpg',
  'duration_ms': kind == 'movie' ? 9300000 : null,
  'external_id': id.split(':').last,
};

Future<(int, Map<String, Object?>)> _route(HttpRequest req) async {
  final q = req.uri.queryParameters;
  switch (req.uri.path) {
    case '/status':
      return (
        200,
        {
          'protocol_version': 1,
          'app': 'Example Provider',
          'catalog_id': 'example-media',
          'capabilities': [
            'search',
            'details',
            'streams',
            'subtitles',
            'voiceovers',
            'paging',
          ],
        },
      );
    case '/search':
      final items = [
        _item(_movieId, 'movie', 'Example Feature'),
        _item(_showId, 'series', 'Example Show'),
      ];
      final filtered = q['q'] == null || q['q']!.isEmpty
          ? items
          : items
                .where(
                  (i) => (i['title'] as String).toLowerCase().contains(
                    q['q']!.toLowerCase(),
                  ),
                )
                .toList();
      return (
        200,
        {
          'query': q['q'] ?? '',
          'canonical': q['q'] ?? '',
          'took_ms': 1,
          'segments': [
            {
              'id': 'example-provider',
              'label': 'Example Provider',
              'provider': 'example-provider',
              'status': 'ok',
              'item_count': filtered.length,
            },
          ],
          'items': filtered,
          'filtered_out': 0,
          'next_page': null,
          'has_more': false,
        },
      );
    case '/details':
      if (q['id'] == _movieId) {
        return (
          200,
          {
            'item': _item(_movieId, 'movie', 'Example Feature'),
            'voiceovers': [
              {'id': 'en', 'label': 'English', 'lang': 'en', 'default': true},
              {
                'id': 'uk',
                'label': 'Ukrainian',
                'lang': 'uk',
                'default': false,
              },
            ],
            'seasons': <Object?>[],
            'episodes': <Object?>[],
          },
        );
      }
      if (q['id'] == _showId) {
        return (
          200,
          {
            'item': _item(_showId, 'series', 'Example Show'),
            'voiceovers': [
              {'id': 'en', 'label': 'English', 'lang': 'en', 'default': true},
            ],
            'seasons': [
              {'number': 1, 'label': 'Season 1', 'episode_count': 2},
            ],
            'episodes': [
              {
                'id': 'example-provider:example-show:1:1',
                'season': 1,
                'number': 1,
                'title': 'Example Episode One',
                'duration_ms': 3120000,
                'released': '2024-03-01',
                'voiceovers': ['en'],
              },
              {
                'id': 'example-provider:example-show:1:2',
                'season': 1,
                'number': 2,
                'title': 'Example Episode Two',
                'duration_ms': 2980000,
                'released': '2024-03-08',
                'voiceovers': ['en'],
              },
            ],
          },
        );
      }
      return (404, {'error': 'no such item'});
    case '/streams':
      if (q['id'] == _movieId ||
          q['id'] == 'example-provider:example-show:1:1') {
        return (
          200,
          {
            'streams': [
              {
                'url': 'https://cdn.example/hls/x/master.m3u8',
                'quality': '1080p',
                'voiceover': q['voiceover'] ?? 'en',
                'headers': {
                  'Referer': 'https://catalog.example/',
                  'User-Agent': 'Kadrbox/1.0',
                },
              },
            ],
            'subtitles': [
              {
                'url': 'https://cdn.example/subs/x.en.vtt',
                'label': 'English',
                'lang': 'en',
                'format': 'vtt',
                'headers': {'Referer': 'https://catalog.example/'},
              },
            ],
          },
        );
      }
      return (404, {'error': 'no streams'});
    default:
      return (404, {'error': 'not found'});
  }
}

void main() {
  late HttpServer server;
  late CatalogClient client;

  setUp(() async {
    server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    client = CatalogClient(baseUrl: 'http://127.0.0.1:${server.port}');
    unawaited(() async {
      await for (final req in server) {
        final (code, body) = await _route(req);
        req.response.statusCode = code;
        req.response.headers.contentType = ContentType.json;
        req.response.write(jsonEncode(body));
        await req.response.close();
      }
    }());
  });

  tearDown(() async {
    client.dispose();
    await server.close(force: true);
  });

  test('handshake -> search -> details -> streams round trip', () async {
    final status = await client.handshake();
    expect(status.protocolVersion, 1);
    expect(status.catalogId, 'example-media');
    expect(status.app, 'Example Provider');
    expect(status.supports('streams'), isTrue);
    expect(status.compatibilityWarning, isNull);

    final search = await client.search(q: 'Example');
    final segments = search['segments'] as List;
    expect(segments, isA<List>());
    expect((segments.single as Map)['id'], 'example-provider');
    final items = search['items'] as List;
    expect(items, hasLength(2));
    final movie = items.first as Map<String, dynamic>;
    expect(movie['kind'], 'movie');
    expect(movie['poster_url'], startsWith('https://cdn.example/'));

    final details = await client.details(id: _showId);
    expect((details['item'] as Map)['kind'], 'series');
    expect(details['seasons'], hasLength(1));
    expect(details['episodes'], hasLength(2));
    final episode = (details['episodes'] as List).first as Map<String, dynamic>;
    expect(episode['season'], 1);
    expect(episode['number'], 1);
    expect(episode['voiceovers'], ['en']);

    final movieDetails = await client.details(id: _movieId);
    expect(movieDetails['seasons'], isEmpty);
    expect(movieDetails['episodes'], isEmpty);

    final streams = await client.streams(id: episode['id'] as String);
    final streamList = streams['streams'] as List;
    expect(streamList, hasLength(1));
    final stream = streamList.single as Map<String, dynamic>;
    expect(stream['url'], startsWith('https://cdn.example/hls/'));
    expect(stream['quality'], '1080p');
    expect(
      (stream['headers'] as Map).keys,
      containsAll(<String>['Referer', 'User-Agent']),
    );
    final subtitles = streams['subtitles'] as List;
    expect(subtitles, hasLength(1));
    expect((subtitles.single as Map)['format'], 'vtt');
  });

  test(
    'unknown item ids surface as a 404 catalog error, not garbage',
    () async {
      await expectLater(
        client.details(id: 'example-provider:nope'),
        throwsA(
          isA<CatalogException>().having(
            (e) => e.statusCode,
            'statusCode',
            404,
          ),
        ),
      );
      await expectLater(
        client.streams(id: 'example-provider:nope'),
        throwsA(isA<CatalogException>()),
      );
    },
  );

  test(
    'empty-query browse (the home listing) returns the fixture items',
    () async {
      final browse = await client.search();
      expect(browse['items'], hasLength(2));
      expect(browse['has_more'], isFalse);
      expect(browse['next_page'], isNull);
    },
  );
}
