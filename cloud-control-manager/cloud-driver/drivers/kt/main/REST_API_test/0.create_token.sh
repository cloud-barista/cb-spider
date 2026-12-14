echo "curl -v -s -X POST https://api.ucloudbiz.olleh.com/d1/identity/auth/tokens"
curl -v -s -X POST 'https://api.ucloudbiz.olleh.com/d1/identity/auth/tokens' --header 'Content-Type: application/json' \
--data-raw '
{ 
  "auth": {
    "identity": {
      "methods": ["password"],
      "password": {
        "user": {
          "domain": { 
            "id": "default" 
          },
          "name": "~~~~~@~~~~~~~~",
          "password": "XXXXXXXXXX"
        }
      }
    },

    "scope": {
      "project": {
        "domain": {
          "id": "default"
        },
        "name": "~~~~~@~~~~~~~~"
      }
    }
  }
}' ; echo 

echo -e "\n"

# When entering a String, do not wrap it in [] brackets.
