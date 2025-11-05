# Apisix Validator

## Use Case
Currently APISIX Ingress controller does not prevent duplicate ApisixRoute with the same path to be created. The ApisixRoute created later will take precedence causing an inappropriate behaviour. This Apisix Validation Service is meant to prevent duplicate ApisixRoutes with the same path in the same ingressClass to be created.

## NOTES:

For example, to disable, you can patch the ValidatingWebhookConfiguration to an invalid service path:
```
kubectl patch validatingwebhookconfiguration apisixroute-validator --type=json -p='[{"op": "remove", "path": "/webhooks/0/rules"}]'
```
Or just delete the ValidatingWebhookConfiguration resource

To re-enable, just sync the ValidatingWebhookConfiguration