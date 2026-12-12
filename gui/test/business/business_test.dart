import 'dart:async';
import 'dart:convert';

import 'package:flutter/material.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:sidravia_gui/business/business_controller.dart';
import 'package:sidravia_gui/business/server_messages_panel.dart';
import 'package:sidravia_gui/features/home/connection_information_view.dart';
import 'package:sidravia_gui/ipc/sidravia_ipc_client.dart';
import 'package:sidravia_gui/ipc/ipc_models.dart';

const vector =
    '{"sessionId":"s","runGeneration":9007199254740993,"revision":18446744073709551615,"current":true,"statisticsSupported":true,"textSupported":true,"statistics":{"receivedAt":"2026-11-14T01:02:03Z","source":"server_login","scope":"server_billing_history","trafficBytes":0,"balanceCents":null},"messages":[{"id":"1","receivedAt":"2026-11-14T01:02:03Z","text":"Hello"}],"updatedAt":"2026-11-14T01:02:03Z"}';
BusinessSnapshot sample({String id = 's', int gen = 1, int revision = 2}) =>
    decodeBusiness(
      vector
          .replaceFirst('"s"', jsonEncode(id))
          .replaceFirst('9007199254740993', '$gen')
          .replaceFirst('18446744073709551615', '$revision'),
    );
SessionSummary session({String id = 's', int gen = 1}) => SessionSummary(
  id: id,
  displayName: '',
  accountName: 'test',
  state: SessionState.authenticated,
  intent: SessionIntent.maintainAuthentication,
  protocolSocket: NetworkProtocolSocket(
    state: 'open',
    runGeneration: BigInt.from(gen),
  ),
);

class Query implements BusinessQuery {
  final done = Completer<BusinessSnapshot>();
  int cancels = 0;
  @override
  Future<BusinessSnapshot> get result => done.future;
  @override
  Future<void> cancel() async {
    cancels++;
  }
}

class BusinessClient implements SidraviaBusinessClient {
  final queries = <Query>[];
  @override
  BusinessQuery queryBusiness(String id) {
    final q = Query();
    queries.add(q);
    return q;
  }
}

void main() {
  test('independent nullable strict business contract', () {
    final v = decodeBusiness(vector);
    expect(v.revision, BigInt.parse('18446744073709551615'));
    expect(v.runGeneration, BigInt.parse('9007199254740993'));
    expect(v.statistics!.trafficBytes, 0);
    expect(v.statistics!.balanceCents, isNull);
    for (final bad in [
      vector.replaceFirst('"current":true', '"current":null'),
      vector.replaceFirst('"Hello"', r'"\u001bhello"'),
      vector.replaceFirst('"Hello"', r'"\ud800"'),
      vector.replaceFirst('"balanceCents":null', '"balanceCents":2147483648'),
      vector.replaceFirst(
        '"scope":"server_billing_history"',
        '"scope":"monthly"',
      ),
      vector.replaceFirst('"textSupported":true', '"textSupported":false'),
      vector.replaceFirst('"messages":[', '"messages":null,"extra":['),
    ]) {
      expect(() => decodeBusiness(bad), throwsA(isA<IpcProtocolException>()));
    }
  });
  testWidgets(
    'generation invalidates old response and visibility cancels one query',
    (tester) async {
      final c = BusinessController(pollDelay: const Duration(seconds: 5));
      final client = BusinessClient();
      void update(SessionSummary s, bool visible) => c.update(
        connection: client,
        client: client,
        session: s,
        visible: visible,
      );
      update(session(), true);
      expect(client.queries, hasLength(1));
      update(session(gen: 2), true);
      expect(client.queries.first.cancels, 1);
      expect(client.queries, hasLength(1));
      client.queries.first.done.complete(sample());
      await tester.pump();
      expect(c.snapshot, isNull);
      expect(client.queries, hasLength(2));
      client.queries.last.done.complete(sample(gen: 2));
      await tester.pump();
      expect(c.snapshot!.runGeneration, BigInt.two);
      await tester.pump(const Duration(seconds: 5));
      expect(client.queries, hasLength(3));
      update(session(gen: 2), false);
      expect(client.queries.last.cancels, 1);
      client.queries.last.done.complete(sample(gen: 2, revision: 1));
      await tester.pump();
      expect(c.snapshot!.revision, BigInt.two);
      await tester.pump(const Duration(seconds: 20));
      expect(client.queries, hasLength(3));
      update(session(gen: 2), true);
      expect(client.queries, hasLength(4));
      client.queries.last.done.completeError(
        const IpcRequestFailure('unknown_method'),
      );
      await tester.pump();
      expect(c.unsupported, isTrue);
      expect(c.snapshot, isNull);
      await tester.pump(const Duration(seconds: 20));
      expect(client.queries, hasLength(4));
      await c.close();
      c.dispose();
    },
  );
  testWidgets('server messages occupy space only with content or feedback', (
    tester,
  ) async {
    final c = BusinessController();
    final client = BusinessClient();
    final at = DateTime.utc(2026, 11, 14, 1);
    final panel = find.byType(ServerMessagesPanel);
    final card = find.byKey(const ValueKey('home-messages-card'));
    final heading = find.text('服务器消息');
    final stats = find.text('余额');
    var revision = 0;
    c.update(
      connection: client,
      client: client,
      session: session(),
      visible: true,
    );
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: Column(
            children: [
              ConnectionInformationView(controller: c),
              ServerMessagesPanel(controller: c),
            ],
          ),
        ),
      ),
    );
    Future<void> deliver({
      List<ServerTextMessage> messages = const [],
      bool textSupported = true,
      bool statisticsSupported = true,
    }) async {
      if (revision != 0) await tester.pump(c.pollDelay);
      client.queries.last.done.complete(
        BusinessSnapshot(
          sessionId: 's',
          runGeneration: BigInt.one,
          revision: BigInt.from(++revision),
          current: true,
          statisticsSupported: statisticsSupported,
          textSupported: textSupported,
          statistics: statisticsSupported ? AccountStatistics(at, 1, 2) : null,
          messages: messages,
          updatedAt: at,
        ),
      );
      await tester.pumpAndSettle();
    }

    void expectEmptyPanel() {
      expect(heading, findsNothing);
      expect(card, findsNothing);
      expect(find.text('暂无消息'), findsNothing);
      expect(tester.getSize(panel).height, 0);
    }

    expectEmptyPanel();
    await deliver();
    expectEmptyPanel();
    expect(stats, findsOneWidget);
    expect(find.text('历史计费流量'), findsOneWidget);

    final older = ServerTextMessage('1', at, 'Hello');
    final latest = ServerTextMessage(
      '2',
      at.add(const Duration(minutes: 1)),
      'Latest',
    );
    await deliver(messages: [latest]);
    expect(heading, findsOneWidget);
    expect(card, findsOneWidget);
    expect(find.text('Latest'), findsOneWidget);
    expect(find.byType(SelectableText), findsNothing);
    await tester.tap(heading);
    await tester.pumpAndSettle();
    expect(find.widgetWithText(SelectableText, 'Latest'), findsOneWidget);
    await tester.tap(heading);
    await tester.pumpAndSettle();
    expect(find.byType(SelectableText), findsNothing);

    await deliver(messages: [older, latest]);
    expect(find.text('Latest'), findsOneWidget);
    expect(find.text('Hello'), findsNothing);
    await tester.tap(heading);
    await tester.pumpAndSettle();
    expect(find.text('Hello'), findsOneWidget);
    expect(
      tester.getTopLeft(find.widgetWithText(SelectableText, 'Latest')).dy,
      lessThan(tester.getTopLeft(find.text('Hello')).dy),
    );

    await deliver();
    expectEmptyPanel();
    expect(find.text('Hello'), findsNothing);
    expect(stats, findsOneWidget);
    await deliver(textSupported: false);
    expectEmptyPanel();
    expect(stats, findsOneWidget);
    await deliver(statisticsSupported: false);
    expectEmptyPanel();
    expect(stats, findsNothing);
    await deliver(textSupported: false, statisticsSupported: false);
    expectEmptyPanel();

    await tester.pump(c.pollDelay);
    client.queries.last.done.completeError(
      const IpcRequestFailure('session_business_unavailable'),
    );
    await tester.pumpAndSettle();
    expect(find.text('暂未更新账户数据'), findsOneWidget);
    expect(heading, findsNothing);
    await tester.pump(c.pollDelay);
    client.queries.last.done.completeError(
      const IpcRequestFailure('unknown_method'),
    );
    await tester.pumpAndSettle();
    expect(find.text('当前后台不支持账户服务'), findsOneWidget);
    expect(heading, findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
    await c.close();
    c.dispose();
  });

  testWidgets('account summary keeps zero separate from absent balance', (
    tester,
  ) async {
    final c = BusinessController();
    final client = BusinessClient();
    c.update(
      connection: client,
      client: client,
      session: session(),
      visible: true,
    );
    client.queries.single.done.complete(sample());
    await tester.pump();
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: Column(
            children: [
              ConnectionInformationView(controller: c),
              ServerMessagesPanel(controller: c),
            ],
          ),
        ),
      ),
    );
    expect(find.text('暂无数据'), findsOneWidget);
    expect(find.text('0.00\u00a0MiB'), findsOneWidget);
    expect(find.text('Hello'), findsOneWidget);
    expect(find.byType(SelectableText), findsNothing);
    await tester.tap(find.text('服务器消息'));
    await tester.pumpAndSettle();
    expect(find.byType(SelectableText), findsOneWidget);
    c.dispose();
  });
}
