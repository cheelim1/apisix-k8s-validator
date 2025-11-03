# APISIX Validator
Using Validation Admission Webhook [Link](https://kubernetes.io/docs/reference/access-authn-authz/extensible-admission-controllers/#experimenting-with-admission-webhooks)

## Use Case
Currently APISIX Ingress controller does not prevent duplicate ApisixRoute with the same path to be created. The ApisixRoute created later will take precedence causing an inappropriate behaviour. This Apisix Validation Service is meant to prevent duplicate ApisixRoutes with the same path in the same ingressClass to be created.

### Test Cases;
1. Able to update an existing ApisixRoute if there is no other ApisixRoute with conflicting path
2. Able to create ApisixRoute with same path if the host name is different
3. Prevent creating/updating ApisixRoute if another ApisixRoute exists with the same hostname, ingressClassName and path exists in the cluster.
4. Able to delete ApisixRoute via ArgoCD console.
