import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks, stripTypeScriptTypes } from 'node:module';
import { resolveArkTSImport } from './support/arkts-import.mjs';

registerHooks({
  resolve(specifier, context, next) {
    if (context.parentURL?.includes('/entry/src/main/ets/') && specifier.startsWith('.'))
      return resolveArkTSImport(specifier, context.parentURL);
    return next(specifier, context);
  }
});

const { nativeActionOrder } = await import('../entry/src/main/ets/core/UIPlacementProjection.ts');
const { conversationActionLayout } = await import('../entry/src/main/ets/core/ConversationPlacements.ts');
const source = readFileSync(new URL('../entry/src/main/ets/components/Conversation.ets', import.meta.url), 'utf8');
const methods = ['messageMore', 'messagePinned', 'messageMenuIds', 'liftActions', 'messageFooterIDs',
  'canSelectMessageText', 'canUseMessageRevision', 'messageAction', 'showMenuTranslation', 'runMessageAction'];
const code = methods.map(name => {
  const start = source.indexOf('  private ' + name + '(');
  assert.ok(start >= 0, name);
  const firstLine = source.slice(start, source.indexOf('\n', start));
  return firstLine.endsWith('}') ? firstLine : source.slice(start, source.indexOf('\n  }', start) + 4);
}).join('\n');
const Host = new Function('nativeActionOrder', 'tr', 'Symbols', '$r', 'translationActionLabel',
  stripTypeScriptTypes('class Host {\n' + code + '\n}') + '\nreturn Host;')(nativeActionOrder, key => key, {}, key => key, () => 'reply_translate');

function fixture() {
  const events = [];
  const owned = { id: 'reply', itemId: 'reply', ownerTarget: 'active-chat', role: 'assistant', text: 'A reply' };
  const host = Object.assign(new Host(), {
    active: true,
    model: { target: () => owned.ownerTarget },
    revisions: { canFork: () => true, canRewind: () => true, canRewindCode: () => true },
    messagePlacements: conversationActionLayout(undefined, 'compact', 'messages'),
    messageEligibility: () => ({}),
    canStarMessage: () => false,
    canForwardMessage: () => true,
    translationEntry: () => undefined,
    offersInlineTranslateButton: () => true,
    isTranslationCandidate: () => true,
    effectiveReplyUsage: () => ({ output: 10 }),
    liftEditLabelKey: () => '',
    captureRevisionMenuLease: message => events.push(['lease', message.id]),
    openRewindConfirmation: (message, variant) => events.push([variant, message.id]),
    copyMessage: message => events.push(['copy', message.id]),
  });
  return { host, owned, events };
}

test('the default puts common message actions in the native long press and keeps the existing reply footer', () => {
  const { host, owned } = fixture();
  assert.deepEqual(host.liftActions(owned),
    ['core/message.copy', 'core/message.select-text', 'core/message.quote', 'core/message.forward']);
  assert.deepEqual(host.messageFooterIDs(owned), ['core/message.translate', 'core/message.turn-usage']);
  assert.ok(host.messageMenuIds(owned, true).includes('core/message.copy'));
  assert.ok(host.messageMenuIds(owned, false).includes('core/message.translate'));
  assert.ok(!host.messageMenuIds(owned, false).includes('core/message.turn-usage'));
});

test('moving and hiding message actions changes their native entry points and keeps host revision checks', () => {
  const { host, owned, events } = fixture();
  const layout = host.messagePlacements;
  layout.visibility.set('core/message.copy', 'hidden');
  layout.visibility.set('core/message.translate', 'more');
  layout.visibility.set('core/message.turn-usage', 'more');
  layout.visibility.set('core/message.rewind-code', 'pinned');
  assert.ok(!host.liftActions(owned).includes('core/message.copy'));
  assert.ok(!host.messageMenuIds(owned, false).includes('core/message.copy'));
  assert.deepEqual(host.messageFooterIDs(owned), ['core/message.rewind-code']);
  assert.ok(host.messageMenuIds(owned, true).includes('core/message.turn-usage'));
  assert.ok(host.messageMenuIds(owned, true).includes('core/message.translate'));
  host.runMessageAction(owned, 'core/message.copy');
  host.runMessageAction(owned, 'core/message.rewind-code', undefined, true);
  assert.deepEqual(events, [['lease', 'reply'], ['code_and_conversation', 'reply']]);
  host.viewingHistory = true;
  assert.ok(!host.messageFooterIDs(owned).includes('core/message.rewind-code'));
  host.runMessageAction(owned, 'core/message.rewind-code', undefined, true);
  assert.equal(events.length, 2);
});

test('a live translation toggle follows its selected placement', () => {
  const { host, owned } = fixture();
  const translate = 'core/message.translate';
  host.translationEntry = () => ({ running: true, shown: true });
  assert.ok(host.messageFooterIDs(owned).includes(translate));
  host.messagePlacements.visibility.set(translate, 'more');
  assert.ok(!host.messageFooterIDs(owned).includes(translate));
  assert.ok(host.messageMenuIds(owned, false).includes(translate));
  host.messagePlacements.visibility.set(translate, 'hidden');
  assert.ok(!host.messageFooterIDs(owned).includes(translate));
  assert.ok(!host.messageMenuIds(owned, false).includes(translate));
});
