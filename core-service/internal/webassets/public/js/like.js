// "More like this": the files that show the same kind of thing (#/like/<id>).
// Search by picture has to be on (Settings → Search by picture).

import { state } from './store.js';
import { isPeerRow } from './media-url.js';
import { navigate } from './router.js';

export const canFindLike = (file) => !!state.pictureSearch && file?.id != null && !isPeerRow(file) && ['images', 'videos'].includes(file.type);

export const findLike = (id) => navigate(`#/like/${id}`);
