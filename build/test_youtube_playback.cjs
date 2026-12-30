// Explicit, opt-in end-to-end check. Never load a personal browser profile or
// print the signed media URLs, cookies, or response bodies.
const {chromium} = require('playwright');
const fs = require('node:fs/promises');
const os = require('node:os');
const path = require('node:path');

async function watch(browser, id) {
  const page = await browser.newPage();
  const protocols = new Set();
  const errors = new Set();
  try {
    const cdp = await browser.newCDPSession(page);
    await cdp.send('Network.enable');
    cdp.on('Network.responseReceived', ({response}) => {
      const url = new URL(response.url);
      if (url.hostname.endsWith('.googlevideo.com') && url.pathname === '/videoplayback') {
        if (response.status >= 200 && response.status < 300) protocols.add(response.protocol);
        else errors.add('HTTP ' + response.status);
      }
    });
    page.on('requestfailed', req => {
      if (new URL(req.url()).hostname.endsWith('.googlevideo.com')) {
        const code = req.failure()?.errorText?.match(/^net::ERR_[A-Z_]+/)?.[0];
        if (code && code !== 'net::ERR_ABORTED') errors.add(code);
      }
    });
    await page.goto('https://www.youtube.com/watch?v=' + id,
      {waitUntil: 'domcontentloaded', timeout: 22000});
    let start;
    const deadline = Date.now() + 35000;
    while (Date.now() < deadline) {
      await page.waitForTimeout(1000);
      const sample = await page.evaluate(expected => {
        const player = document.getElementById('movie_player');
        const video = player?.querySelector('video');
        if (!video || player.classList.contains('ad-showing') ||
            player.getVideoData?.().video_id !== expected) return null;
        video.muted = true;
        if (video.paused) video.play().catch(() => {});
        const q = video.getVideoPlaybackQuality();
        return {time: video.currentTime, frames: q.totalVideoFrames - q.droppedVideoFrames};
      }, id);
      if (!sample) { start = null; continue; }
      if (!start || sample.time < start.time || sample.frames < start.frames) start = sample;
      const elapsed = sample.time - start.time;
      const frames = sample.frames - start.frames;
      if (elapsed >= 5 && frames >= 30 && protocols.size) {
        console.log(id, 'PASS', elapsed.toFixed(1) + 's', frames + ' frames', [...protocols].join(', '));
        return true;
      }
    }
    console.error(id, 'FAIL', 'playback not confirmed', ...errors);
    return false;
  } catch (error) {
    console.error(id, 'FAIL', error.name, ...errors);
    return false;
  } finally {
    await page.close();
  }
}

async function main() {
  const dir = await fs.mkdtemp(path.join(os.tmpdir(), 'privetzapret-playback-'));
  let browser;
  try {
    const secure = process.argv.includes('--google-dns');
    if (secure) {
      const config = JSON.stringify({dns_over_https: {
        mode: 'secure', templates: 'https://dns.google/dns-query{?dns}'
      }});
      await fs.mkdir(path.join(dir, 'Default'));
      for (const file of ['Local State', 'Default/Preferences']) {
        await fs.writeFile(path.join(dir, file), config, {mode: 0o600});
      }
    }
    console.log(secure ? 'Test profile with Google DoH' : 'Test profile with default DNS');
    browser = await chromium.launchPersistentContext(dir, {
      executablePath: process.env.PRIVETZAPRET_BROWSER || chromium.executablePath(), headless: true,
      args: ['--mute-audio', '--autoplay-policy=no-user-gesture-required', '--no-proxy-server']
    });
    for (const id of ['aqz-KE-bpKQ', 'jNQXAC9IVRw']) {
      if (!await watch(browser, id)) process.exitCode = 1;
    }
  } finally {
    try { await browser?.close(); } finally {
      await fs.rm(dir, {recursive: true, force: true, maxRetries: 4});
    }
  }
}

main().catch(error => {
  console.error('Browser check failed. Verify the Playwright install and browser path.', error.name);
  process.exitCode = 1;
});
