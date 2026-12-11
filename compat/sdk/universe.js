// Probes the Node Pub/Sub client with an emulator key in ADC: each line is
// "<case> OK <result>" or "<case> ERR <error>".
const {PubSub} = require('@google-cloud/pubsub');
const [projectId, suffix] = process.argv.slice(2);
// A client whose stub creation fails also rejects its other stubs in the
// background; the case has already recorded that error.
process.on('unhandledRejection', () => {});

async function probe(name, opts, topic) {
  try {
    const [t] = await new PubSub({projectId, ...opts}).createTopic(topic, {timeout: 10000, maxRetries: 0});
    console.log(name, 'OK', t.name);
  } catch (e) {
    console.log(name, 'ERR', String(e.message).replace(/\s+/g, ' ').slice(0, 300));
  }
}

(async () => {
  await probe('pubsub-emulator', {}, `node-a-${suffix}`);
  // Any universeDomain turns emulator mode off unless emulatorMode is set.
  await probe('pubsub-emulator-universe', {universeDomain: 'groundfog.invalid', emulatorMode: true}, `node-b-${suffix}`);
  // The emulator's insecure channel skips the universe check, so the key
  // needs no GOOGLE_CLOUD_UNIVERSE_DOMAIN either.
  const universe = process.env.GOOGLE_CLOUD_UNIVERSE_DOMAIN;
  delete process.env.GOOGLE_CLOUD_UNIVERSE_DOMAIN;
  await probe('pubsub-emulator-no-env', {}, `node-d-${suffix}`);
  if (universe !== undefined) process.env.GOOGLE_CLOUD_UNIVERSE_DOMAIN = universe;
  delete process.env.PUBSUB_EMULATOR_HOST;
  delete process.env.CLOUDSDK_API_ENDPOINT_OVERRIDES_PUBSUB;
  await probe('pubsub-no-override', {universeDomain: 'groundfog.invalid'}, `node-c-${suffix}`);
  process.exit(0);
})();
