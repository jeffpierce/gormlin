import { fetchIndex, stableBuilds, newestOnChromiumLine } from './pin-index.mjs';

function describe(label, build) {
  console.log(`${label}: CEF ${build.cefVersion} / Chromium ${build.chromiumVersion}`);
  for (const [platform, file] of Object.entries(build.files)) {
    console.log(`  ${platform}: ${file.name} (${file.size} bytes, SHA-1 ${file.sha1})`);
  }
}

// Exit code is the contract: 0 pinned build is the newest stable, 10 an update exists.
export async function check(pin) {
  const builds = stableBuilds(await fetchIndex());
  const pinned = `${pin.cefVersion}+chromium-${pin.chromiumVersion}`;
  console.log(`Pinned: CEF ${pin.cefVersion} / Chromium ${pin.chromiumVersion}`);
  if (!builds.some((b) => b.cefVersion === pinned)) {
    throw new Error(`Pinned build ${pinned} is not a stable three-platform build in the CEF index`);
  }
  describe('Newest on the pinned Chromium line', newestOnChromiumLine(builds, pin.chromiumVersion));
  const newest = builds.at(-1);
  describe('Newest stable', newest);
  if (newest.cefVersion === pinned) {
    console.log('Up to date.');
    return 0;
  }
  console.log(`Update available: node tools/cef/pin.mjs update ${newest.cefVersion.split('+')[0]}`);
  return 10;
}
