// Package notify envia notificações por e-mail aos usuários: montagem da
// mensagem (texto puro UTF-8, protegida contra header injection), envio via
// SMTP (net/smtp) e o handler que consome o evento video.failed.
package notify
