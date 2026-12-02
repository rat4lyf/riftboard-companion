// Riftboard Live Test — stands in for Twitch's extension helper (twitch-ext.min.js).
// Supplies a local "authorization", player context and visibility, and points the
// overlay's backend requests at the local test server instead of FalixNodes.
(function () {
  'use strict';
  var FAKE_ORIGIN = 'https://riftboard.local';
  var realFetch = window.fetch.bind(window);
  window.fetch = function (input, init) {
    if (typeof input === 'string' && input.indexOf(FAKE_ORIGIN) === 0) {
      input = location.origin + input.slice(FAKE_ORIGIN.length);
    }
    return realFetch(input, init);
  };

  var auth = { channelId: 'local-test', clientId: 'riftboard-live-test', token: 'local-test-token', userId: 'ULOCALTEST' };
  var context = { arePlayerControlsVisible: false, hlsLatencyBroadcaster: 0, platform: 'web', mode: 'viewer', theme: 'dark' };
  var visible = true;
  var authCallbacks = [], contextCallbacks = [], visibilityCallbacks = [];
  function later(fn) { setTimeout(fn, 0); }

  window.Twitch = {
    ext: {
      version: 'riftboard-live-test',
      environment: 'local',
      onAuthorized: function (cb) { authCallbacks.push(cb); later(function () { cb(auth); }); },
      onContext: function (cb) { contextCallbacks.push(cb); later(function () { cb(context, Object.keys(context)); }); },
      onVisibilityChanged: function (cb) { visibilityCallbacks.push(cb); },
      onError: function () {},
      onHighlightChanged: function () {},
      onPositionChanged: function () {},
      actions: { minimize: function () {}, followChannel: function () {}, requestIdShare: function () {} },
      listen: function () {}, unlisten: function () {}, send: function () {},
      rig: { log: function () { console.log.apply(console, arguments); } },
      viewer: { opaqueId: 'ULOCALTEST', role: 'viewer', isLinked: false }
    }
  };

  // The test page drives player context (e.g. Twitch's control bar) through postMessage.
  window.addEventListener('message', function (event) {
    if (event.origin !== location.origin || !event.data || event.data.type !== 'riftboard-livetest') return;
    if (event.data.context) {
      var changed = [];
      for (var key in event.data.context) {
        if (context[key] !== event.data.context[key]) { context[key] = event.data.context[key]; changed.push(key); }
      }
      if (changed.length) contextCallbacks.forEach(function (cb) { cb(context, changed); });
    }
    if (typeof event.data.visible === 'boolean' && event.data.visible !== visible) {
      visible = event.data.visible;
      visibilityCallbacks.forEach(function (cb) { cb(visible, context); });
    }
  });
})();
