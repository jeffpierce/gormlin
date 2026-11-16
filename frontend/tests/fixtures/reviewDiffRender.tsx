import { renderToStaticMarkup } from 'react-dom/server.browser';
import { ReviewDiffFile } from '../../src/review/ReviewDiffFile';
import { changesetFiles } from './reviewDiffChangeset';
export { REVIEW_DIFF_FIRST_ROWS } from '../../src/review/reviewDiffWindow';

/** One fixture file's review section as static HTML, with the diff lines it was drawn from. */
export function renderReviewDiffFile(index: number, compact = false) {
  const { file, diff } = changesetFiles[index];
  const html = renderToStaticMarkup(<ReviewDiffFile file={file} diff={diff} index={index} total={changesetFiles.length} elementRef={() => {}} compact={compact} />);
  return { html, path: file.path, lines: diff.lines };
}
