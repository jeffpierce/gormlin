//go:build ceftrustedinput && (windows || linux)

package cef

const brandingProbeMetadata = `
async function readBranding() {
  const data = navigator.userAgentData;
  return {ua: navigator.userAgent, brands: data?.brands, mobile: data?.mobile,
    platform: data?.platform, entropy: await data?.getHighEntropyValues([
      'architecture', 'bitness', 'formFactors', 'fullVersionList', 'model',
      'platformVersion', 'uaFullVersion', 'wow64'
    ])};
}`

const brandingProbeWorkerSource = brandingProbeMetadata + `
importScripts('/imported.js');
self.originalMarker = 'worker-end';
readBranding().then(value => postMessage({...value,
  marker:self.originalMarker, importedUA:self.importedUA,
  importedBrands:self.importedBrands}));`

const brandingProbeModuleSource = brandingProbeMetadata + `
self.moduleMarker = 'module-end';
readBranding().then(value => postMessage({...value, marker:self.moduleMarker}));`

const brandingProbeSharedSource = brandingProbeMetadata + `
onconnect = event => { const port = event.ports[0]; port.start();
  readBranding().then(value => port.postMessage(value)); };`

const brandingProbeSRIWorkerSource = brandingProbeMetadata + `
self.sriMarker = 'integrity-end';
readBranding().then(value => postMessage({...value, marker:self.sriMarker}));`

const brandingProbeInlineWorkerSource = brandingProbeMetadata + `
self.inlineMarker = 'inline-end';
readBranding().then(value => postMessage({...value, marker:self.inlineMarker}));`

const brandingProbeImportSource = `
self.importedUA = navigator.userAgent;
self.importedBrands = navigator.userAgentData.brands;`

const brandingProbePage = `<!doctype html><meta charset=utf-8><title>branding probe</title>
<script>` + brandingProbeMetadata + `
(async () => {
  const workerSource = __WORKER_SOURCE__;
  console.log('BRAND page ' + JSON.stringify(await readBranding()));
  const frame = document.createElement('iframe');
  frame.src = '/frame';
  frame.onload = async () => console.log('BRAND frame ' + JSON.stringify(
    await frame.contentWindow.readBranding()));
  document.body.append(frame);
  addEventListener('message', event => {
    if (event.data?.source === 'brand') console.log('BRAND cross-frame ' +
      JSON.stringify(event.data.value));
  });
  const crossFrame = document.createElement('iframe');
  crossFrame.src = '__CROSS_FRAME_URL__';
  document.body.append(crossFrame);
  const listen = (name, worker, shared=false) => {
    const target = shared ? worker.port : worker;
    target.onmessage = e => console.log('BRAND ' + name + ' ' + JSON.stringify(e.data));
    target.onerror = e => { e.preventDefault(); console.log('BRAND ' + name + '-error ' + JSON.stringify(e.message)); };
    if (shared) target.start();
  };
  await fetch('/headers');
  listen('dedicated', new Worker('/dedicated.js'));
  listen('module', new Worker('/module.js', {type:'module'}));
  listen('chunked', new Worker('/chunked.js'));
  listen('integrity', new Worker('/integrity.js', {integrity:'__INTEGRITY__'}));
  listen('blob', new Worker(URL.createObjectURL(new Blob([workerSource], {type:'text/javascript'}))));
  listen('data', new Worker('data:text/javascript;charset=utf-8,' + encodeURIComponent(workerSource)));
  listen('shared', new SharedWorker('/shared.js'), true);
  await navigator.serviceWorker.register('/service.js');
  const registration = await navigator.serviceWorker.ready;
  const channel = new MessageChannel();
  channel.port1.onmessage = e => console.log('BRAND service ' + JSON.stringify(e.data));
  registration.active.postMessage(null, [channel.port2]);
})().catch(e => console.log('BRAND error ' + JSON.stringify(String(e))));
</script>`
