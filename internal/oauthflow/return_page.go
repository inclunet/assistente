package oauthflow

import "strings"

// BrowserReturnPage presents the callback in the browser language. The application
// reports the final outcome after token exchange and persistence.
func BrowserReturnPage() CallbackPage {
	return CallbackPage{Success: authCallbackPage("received"), Failure: authCallbackPage("error"), ContentType: "text/html; charset=utf-8", HTMLNonce: true}
}

// The callback acknowledges only what the provider returned. Token exchange
// and persistence finish later; the application reports their final result.
func authCallbackPage(outcome string) string {
	page := strings.ReplaceAll(authCallbackHTML, "__OUTCOME__", outcome)
	if outcome == "error" {
		page = strings.Replace(page, "<title>Returning to Assistente</title>", "<title>Authorization failed</title>", 1)
		page = strings.Replace(page, `<h1 id="title">Return received</h1>`, `<h1 id="title">Authorization failed</h1>`, 1)
		page = strings.Replace(page, `<p id="message">Return to Assistente to check the authorization result. You may close this tab.</p>`, `<p id="message">The provider returned an error. Return to Assistente for details. You may close this tab.</p>`, 1)
	}
	return page
}

const authCallbackHTML = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>Returning to Assistente</title>
<style nonce="` + CallbackNoncePlaceholder + `">body{font-family:sans-serif;text-align:center;padding:40px}</style></head>
<body data-outcome="__OUTCOME__">
<h1 id="title">Return received</h1>
<p id="message">Return to Assistente to check the authorization result. You may close this tab.</p>
<script nonce="` + CallbackNoncePlaceholder + `">
(function(){
 var translations={
  en:{received:['Return received','Return to Assistente to check the authorization result. You may close this tab.'],error:['Authorization failed','The provider returned an error. Return to Assistente for details. You may close this tab.']},
  'pt-BR':{received:['Retorno recebido','Volte ao Assistente para conferir o resultado da autorização. Você pode fechar esta aba.'],error:['Falha na autorização','O provedor retornou um erro. Volte ao Assistente para mais informações. Você pode fechar esta aba.']},
  es:{received:['Retorno recibido','Vuelve a Assistente para consultar el resultado de la autorización. Puedes cerrar esta pestaña.'],error:['Error de autorización','El proveedor devolvió un error. Vuelve a Assistente para más información. Puedes cerrar esta pestaña.']}
 };
 var preferred=(navigator.language||'en').toLowerCase();
 var language=preferred.indexOf('pt')===0?'pt-BR':preferred.indexOf('es')===0?'es':'en';
 var value=translations[language][document.body.dataset.outcome];
 document.documentElement.lang=language;
 document.title=value[0];
 document.getElementById('title').textContent=value[0];
 document.getElementById('message').textContent=value[1];
})();
</script></body></html>`
