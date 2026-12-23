// Reads a DuckDuckGo HTML results page. One expression, run in the page.
// Titles and snippets are HTML, as Brave's are; ads and the page's own links stay out.
(function () {
  var results = [];
  document.querySelectorAll('.result:not(.result--ad)').forEach(function (row) {
    var link = row.querySelector('a.result__a');
    var snippet = row.querySelector('.result__snippet');
    if (link) results.push({ title: link.innerHTML, url: link.getAttribute('href') || '', description: snippet ? snippet.innerHTML : '' });
  });
  return {
    results: results,
    none: document.querySelector('.no-results') !== null,
    challenge: document.querySelector('#challenge-form, .anomaly-modal__modal') !== null
  };
})()
