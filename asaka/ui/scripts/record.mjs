import { writeFileSync } from 'node:fs';
import path from 'node:path';

import { inputsHash } from './inputs-hash.mjs';

writeFileSync(path.resolve(import.meta.dirname, '../dist/asaka-ui.json'), `${JSON.stringify({ inputs: inputsHash() }, null, 2)}\n`);
