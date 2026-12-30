// Explicit, opt-in end-to-end check. Never load a personal browser profile or
// print the signed media URLs, cookies, or response bodies.
const {chromium} = require('playwright');
const fs = require('node:fs/promises');
const os = require('node:os');
const path = require('node:path');

async function watch(browser, id, duration) {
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
    let start, previous, lastFrame, nextReport = 30;
    const deadline = Date.now() + (duration + 60) * 1000;
    while (Date.now() < deadline) {
      await page.waitForTimeout(1000);
      const sample = await page.evaluate(expected => {
        const player = document.getElementById('movie_player');
        const video = player?.querySelector('video');
        if (player?.classList.contains('ad-showing')) return {ad: true};
        if (!video || player.getVideoData?.().video_id !== expected) return null;
        video.muted = true;
        if (video.paused) video.play().catch(() => {});
        const q = video.getVideoPlaybackQuality();
        let buffer = 0;
        for (let i = 0; i < video.buffered.length; i++) {
          if (video.buffered.start(i) <= video.currentTime && video.currentTime <= video.buffered.end(i)) {
            buffer = Math.round(video.buffered.end(i) - video.currentTime);
          }
        }
        return {time: video.currentTime, frames: q.totalVideoFrames - q.droppedVideoFrames, buffer};
      }, id);
      const now = Date.now();
      if (sample?.ad) {
        lastFrame = now;
        continue;
      }
      if (sample && sample.time > 0 && sample.frames > 0) {
        if (!start) {
          start = sample;
          lastFrame = now;
        } else if (sample.time + 1 < previous.time) {
          console.error(id, 'FAIL', 'player reset at', Math.floor(previous.time), 'seconds', ...errors);
          return false;
        } else if (sample.time > previous.time && sample.frames !== previous.frames) {
          lastFrame = now;
        }
        previous = sample;
      }
      if (!start) continue;
      if (now - lastFrame >= 12000) {
        console.error(id, 'FAIL', 'stalled at', Math.floor(previous.time), 'seconds',
          'buffer', sample?.buffer ?? 'unknown', 'seconds', ...protocols, ...errors);
        return false;
      }
      if (!sample) continue;
      const elapsed = sample.time - start.time;
      const frames = sample.frames - start.frames;
      if (elapsed >= nextReport) {
        console.log(id, Math.floor(elapsed) + 's', 'buffer', sample.buffer + 's', ...protocols);
        nextReport += 30;
      }
      if (elapsed >= duration && frames >= 30 && protocols.size) {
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
    browser = await chromium.launchPersistentContext(dir, {
      executablePath: process.env.PRIVETZAPRET_BROWSER || chromium.executablePath(), headless: true,
      args: ['--mute-audio', '--autoplay-policy=no-user-gesture-required', '--no-proxy-server']
    });
    const long = process.argv.includes('--long');
    const samples = long ? [['aqz-KE-bpKQ', 180]] : [['aqz-KE-bpKQ', 5], ['jNQXAC9IVRw', 5]];
    for (const [id, seconds] of samples) {
      if (!await watch(browser, id, seconds)) process.exitCode = 1;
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
