// Extension creation witness content script (leaf B of contracts/ram-native.md).
// Keeps the gormlinExtensionWitness marker; on a top-frame page whose URL is
// exactly http://127.0.0.1:<port>/native/<32 lowercase hex>/{A,B} it registers
// the A liveness ping listener, waits (bounded) for the main-world evidence
// handshake (documentElement.dataset.nativeReady === 'yes', set by the page
// script served from native.mjs after the server acknowledges its POST), then
// tells the witness worker which native tab this document is. On A it relays
// the worker's final answer string to this document's sibling /result path.
// No page evidence is posted here: the main world (fixture HTML) owns it.

(function () {
  'use strict';

  if (document.documentElement) {
    document.documentElement.dataset.gormlinExtensionWitness = 'loaded';
  }

  var TAB_PATH = /^\/native\/([0-9a-f]{32})\/([AB])$/;
  var READY_ATTR = 'nativeReady';
  var READY_WAIT_MS = 10000;
  var READY_POLL_MS = 100;
  var ANSWER_WAIT_MS = 25000;
  var ANSWER = /^(OK:[0-9]{1,10}:[0-9]{1,10}:[0-9]{1,10}|FAIL:[a-z0-9_.:-]{1,64})$/;

  if (window.top !== window) return;
  var loc = window.location;
  if (loc.protocol !== 'http:' || loc.hostname !== '127.0.0.1' ||
      loc.port === '' || loc.href !== loc.origin + loc.pathname) return;
  var found = TAB_PATH.exec(loc.pathname);
  if (!found) return;
  var nonce = found[1];
  var tag = found[2];
  var runtime = typeof chrome !== 'undefined' && chrome.runtime ? chrome.runtime : null;
  if (!runtime || typeof runtime.sendMessage !== 'function') return;

  // A answers the worker's liveness ping; register before sending anything.
  if (tag === 'A' && typeof runtime.onMessage.addListener === 'function') {
    runtime.onMessage.addListener(function (request, _sender, respond) {
      if (!request || request.ping !== true) return false;
      respond('alive');
      return false;
    });
  }

  function nativeReady() {
    return document.documentElement.dataset[READY_ATTR] === 'yes';
  }

  function waitForNativeReady() {
    return new Promise(function (resolve) {
      if (nativeReady()) { resolve(true); return; }
      var deadline = Date.now() + READY_WAIT_MS;
      (function poll() {
        if (nativeReady()) { resolve(true); return; }
        if (Date.now() >= deadline) { resolve(false); return; }
        setTimeout(poll, READY_POLL_MS);
      })();
    });
  }

  function postResult(answer) {
    try {
      return fetch('/native/' + nonce + '/result', {
        method: 'POST',
        cache: 'no-store',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'text/plain;charset=UTF-8' },
        body: answer,
      }).then(function () { return true; }, function () { return false; });
    } catch (error) {
      return Promise.resolve(false);
    }
  }

  // One-shot notification; B's reply is irrelevant, so a missing or empty
  // response must not turn into a resend that could repeat worker work.
  function notify(payload) {
    try {
      runtime.sendMessage(payload, function () {
        void runtime.lastError;
      });
    } catch (error) {
      // Missing receiver shows up as absent evidence in the trace.
    }
  }

  // A's message is answered asynchronously with the final answer string. It is
  // sent once: a failure here is final, so the worker cannot run its flow twice.
  function ask(payload) {
    return new Promise(function (resolve, reject) {
      try {
        runtime.sendMessage(payload, function (response) {
          if (runtime.lastError) reject(new Error('message'));
          else resolve(response);
        });
      } catch (error) {
        reject(new Error('message'));
      }
    });
  }

  // Only the contract's answer shapes leave this page; anything else is one
  // fixed stage, never the raw text.
  function normalize(answer) {
    if (typeof answer !== 'string') return 'FAIL:answer';
    if (ANSWER.test(answer)) return answer;
    var stage = /^FAIL:([a-z0-9_.-]{1,64})/.exec(answer);
    return stage ? 'FAIL:' + stage[1] : 'FAIL:answer';
  }

  function withTimeout(promise, ms, detail) {
    return new Promise(function (resolve, reject) {
      var timer = setTimeout(function () { reject(new Error(detail)); }, ms);
      promise.then(function (value) { clearTimeout(timer); resolve(value); },
        function (error) { clearTimeout(timer); reject(error); });
    });
  }

  waitForNativeReady().then(function (ready) {
    if (tag === 'B') {
      if (ready) notify({ nativeTab: 'B' });
      return;
    }
    if (!ready) { postResult('FAIL:ready'); return; }
    withTimeout(ask({ nativeTab: 'A' }), ANSWER_WAIT_MS, 'timeout')
      .then(function (answer) {
        return postResult(normalize(answer));
      }, function (error) {
        return postResult('FAIL:' + (error && error.message === 'timeout' ? 'timeout' : 'message'));
      });
  });
})();
