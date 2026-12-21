import { writeFileSync } from 'node:fs';
import { renderCapPage } from '../apps/bot/src/cap-page/page';

writeFileSync('web/index.html', renderCapPage('__CAP_BASE__'));
