// Package jarspider bridges Android jar spiders (TVBox/CatVod Spider API)
// into the app. The Kotlin implementation loads a spider jar with
// DexClassLoader against the vendored CatVod host API and dispatches the
// classic Spider methods. On platforms without an implementation the
// constructor returns errors.ErrUnsupported.
package jarspider

// Bridge runs jar spiders. Create loads the jar at jarPath (a dex jar in
// app-private storage), instantiates apiClass (a simple class name such as
// "XPath", resolved under com.github.catvod.spider) and calls its
// init(context, ext). The returned handle identifies the instance.
//
// Call dispatches one Spider method by name with JSON arguments and
// returns the spider's JSON string verbatim:
//
//	"home"     {"filter": bool}                        -> homeContent
//	"category" {"tid": string, "pg": string,
//	            "filter": bool, "extend": {string: string}}
//	"detail"   {"ids": [string]}                       -> detailContent
//	"search"   {"key": string, "quick": bool}          -> searchContent
//	"player"   {"flag": string, "id": string,
//	            "vipFlags": [string]}                  -> playerContent
//	"live"     {"url": string}                         -> liveContent
//
// Destroy calls the spider's destroy/close and drops the instance.
//
//mygo:native
type Bridge interface {
	Create(jarPath, apiClass, ext string) (string, error)
	Call(handle, method, argsJSON string) (string, error)
	Destroy(handle string) error
}
