// Checks the in-browser matcher (web/static/local.js) against the Go
// matcher's golden cases. Run: node --test internal/server/jstest/local.test.mjs
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { dirname, join } from 'node:path';

const here = dirname(fileURLToPath(import.meta.url));
await import(pathToFileURL(join(here, '..', 'web', 'static', 'local.js')).href);
const { Matcher } = globalThis.IllionLocal;

const sets = JSON.parse(readFileSync(join(here, '..', '..', 'match', 'testdata', 'vectors.json'), 'utf8'));

test('vectors file is not empty', () => {
  assert.ok(sets.length > 0 && sets.every((s) => s.cases.length > 0));
});

for (const set of sets) {
  test(`JS matcher agrees with Go: ${set.name}`, () => {
    const m = new Matcher(set.entries);
    const mismatches = [];
    for (const c of set.cases) {
      const r = m.match(c.input);
      const got = {
        kind: r.kind,
        id: r.entry ? r.entry.id : undefined,
        corrected: r.corrected || undefined,
        candidates: r.candidates ? r.candidates.map((x) => x.id) : undefined,
      };
      const want = { kind: c.kind, id: c.id, corrected: c.corrected || undefined, candidates: c.candidates };
      try {
        assert.deepEqual(got, want);
      } catch {
        mismatches.push({ input: c.input, got, want });
      }
    }
    assert.deepEqual(mismatches, [], `${mismatches.length} of ${set.cases.length} inputs disagree`);
  });
}
