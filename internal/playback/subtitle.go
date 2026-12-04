package playback

import (
	"context"

	"github.com/arixbit/xiaomu-mobile/internal/subtitle"
)

// SubtitleCandidates searches online subtitles by keyword for the
// playing title. Subtitles stay out of the source interface
// (docs/source-interface.md §2): the playback layer asks the subtitle
// package after Play, by title or Opened.Filename. Network playback
// cannot use Shooter hash matching (that needs a local file), so —
// like the desktop — it goes through ASSRT keyword search. The ASSRT
// token comes from Secrets via the client the host builds;
// subtitle.ErrTokenRequired surfaces as-is for the UI to prompt.
// Rendering downloaded subtitles is the player layer's job, not this
// package's.
func SubtitleCandidates(ctx context.Context, client *subtitle.Client, query string) ([]subtitle.Candidate, error) {
	return client.SearchASSRT(ctx, query)
}
