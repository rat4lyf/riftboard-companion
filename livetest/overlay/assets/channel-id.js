(() => {
  'use strict';

  const result = document.getElementById('channel-result');
  const field = document.getElementById('channel-id');
  const copyButton = document.getElementById('copy-id');
  const status = document.getElementById('status');
  let currentChannelId = '';

  copyButton.addEventListener('click', async () => {
    if (!currentChannelId) return;

    try {
      if (typeof navigator.clipboard?.writeText === 'function') {
        await navigator.clipboard.writeText(currentChannelId);
        status.textContent = 'Channel ID copied.';
        return;
      }
    } catch {
      // Twitch's embedded view may deny clipboard access. Select the ID instead.
    }

    field.focus();
    field.select();
    field.setSelectionRange(0, field.value.length);
    status.textContent = 'Channel ID selected. Press Ctrl+C (Windows) or Command+C (Mac) to copy.';
  });

  const helper = window.Twitch?.ext;
  if (typeof helper?.onAuthorized !== 'function') {
    status.textContent = 'The Twitch Extension Helper is unavailable. Reopen this page from your Extension’s Configuration screen in Twitch Hosted Test.';
    return;
  }

  try {
    helper.onAuthorized((auth) => {
      const channelId = auth?.channelId;
      if (typeof channelId !== 'string' || !/^[1-9]\d*$/.test(channelId)) {
        currentChannelId = '';
        field.value = '';
        result.hidden = true;
        copyButton.disabled = true;
        status.textContent = 'Twitch did not provide a numeric broadcaster channel ID. Reopen the Extension Configuration screen in Twitch Hosted Test.';
        return;
      }

      currentChannelId = channelId;
      field.value = channelId;
      result.hidden = false;
      copyButton.disabled = false;
      status.textContent = 'Your channel ID is ready to copy.';
    });
  } catch {
    status.textContent = 'Twitch could not initialize this page. Reopen your Extension’s Configuration screen in Twitch Hosted Test.';
  }
})();
