echo "curl -v -s -X POST https://api-identity-infrastructure.nhncloudservice.com/v2.0/tokens"
curl -v -s -X POST 'https://api-identity-infrastructure.nhncloudservice.com/v2.0/tokens' --header 'Content-Type: application/json' \
--data-raw '
{ 
  "auth": {
    "tenantId": "XXXXXXXXXX",
    "passwordCredentials": {
      "username": "~~~@~~~.com",
      "password": "XXXXX-API-PaasWord-XXXXX"
      }
    }
  }
}' ; echo 

echo -e "\n"

# Authentication fails with IAM account credentials.
# When entering a String, do not wrap it in [] brackets.
