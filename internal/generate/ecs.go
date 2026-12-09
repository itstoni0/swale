package generate

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/itstoni0/swale/internal/catalog"
	"github.com/itstoni0/swale/internal/discover/ecs"
	"github.com/itstoni0/swale/internal/inventory"
)

// These limits come from the provider schema of aws_ecs_cluster_capacity_providers.
const (
	maxStrategyWeight = 1000
	maxStrategyBase   = 100000
)

// containerInsightsValues are the values that ECS accepts for the containerInsights setting.
var containerInsightsValues = map[string]struct{}{"enabled": {}, "disabled": {}, "enhanced": {}}

// executeCommandLogging are the values that ECS accepts for the execute command logging setting.
var executeCommandLogging = map[string]struct{}{"NONE": {}, "DEFAULT": {}, "OVERRIDE": {}}

// convertECSCluster converts one ECS cluster value that discovery stores as text or JSON.
func convertECSCluster(res inventory.Resource, input catalog.Input) (attrValue, bool, []string, error) {
	value, keys, ok := attributeValue(res, input.From)
	if !ok {
		return attrValue{}, false, nil, nil
	}
	if value == inventory.Redacted {
		return attrValue{}, false, nil, convertErr(res, input.To, "the value is redacted")
	}
	var out any
	var reason string
	switch input.Convert {
	case catalog.ConvertECSInsights:
		out, reason = insightsValue(value)
	case catalog.ConvertECSConfig:
		out, reason = configurationValue(value)
	default:
		out, reason = strategyValue(value)
	}
	if reason != "" {
		return attrValue{}, false, nil, convertErr(res, input.To, reason)
	}
	return attrValue{name: input.To, value: out}, true, keys, nil
}

// insightsValue returns the setting list with one containerInsights item.
func insightsValue(value string) (any, string) {
	if _, ok := containerInsightsValues[value]; !ok {
		return nil, "the text is not enabled, disabled, or enhanced"
	}
	item := lineValue{text: "{ name = " + quoteHCL("containerInsights") + ", value = " + quoteHCL(value) + " }"}
	return listValue{items: []lineValue{item}}, ""
}

// configurationValue returns the configuration object.
// A cluster with no configuration gets null, because the module default sets a configuration.
func configurationValue(value string) (any, string) {
	var config ecs.ClusterConfiguration
	if !decodeStrict(value, &config) || !strings.HasPrefix(strings.TrimSpace(value), "{") {
		return nil, "the text is not a cluster configuration"
	}
	var attrs []attrValue
	if exec := config.ExecuteCommand; exec != nil {
		if exec.Logging != nil {
			if _, ok := executeCommandLogging[*exec.Logging]; !ok {
				return nil, "the execute command logging is not NONE, DEFAULT, or OVERRIDE"
			}
		}
		var execAttrs []attrValue
		execAttrs = appendString(execAttrs, "kms_key_id", exec.KMSKeyID)
		if logs := exec.LogConfiguration; logs != nil {
			var logAttrs []attrValue
			logAttrs = appendBool(logAttrs, "cloud_watch_encryption_enabled", logs.CloudWatchEncryptionEnabled)
			logAttrs = appendString(logAttrs, "cloud_watch_log_group_name", logs.CloudWatchLogGroupName)
			logAttrs = appendBool(logAttrs, "s3_bucket_encryption_enabled", logs.S3BucketEncryptionEnabled)
			logAttrs = appendString(logAttrs, "s3_bucket_name", logs.S3BucketName)
			logAttrs = appendString(logAttrs, "s3_key_prefix", logs.S3KeyPrefix)
			execAttrs = append(execAttrs, attrValue{name: "log_configuration", value: objectOrEmpty(logAttrs)})
		}
		execAttrs = appendString(execAttrs, "logging", exec.Logging)
		attrs = append(attrs, attrValue{name: "execute_command_configuration", value: objectOrEmpty(execAttrs)})
	}
	if storage := config.ManagedStorage; storage != nil {
		var storageAttrs []attrValue
		storageAttrs = appendString(storageAttrs, "fargate_ephemeral_storage_kms_key_id", storage.FargateEphemeralStorageKMSKeyID)
		storageAttrs = appendString(storageAttrs, "kms_key_id", storage.KMSKeyID)
		attrs = append(attrs, attrValue{name: "managed_storage_configuration", value: objectOrEmpty(storageAttrs)})
	}
	if len(attrs) == 0 {
		return lineValue{text: "null"}, ""
	}
	return objectValue{attrs: attrs}, ""
}

// strategyValue returns the default capacity provider strategy map.
// The map key is the capacity provider name.
func strategyValue(value string) (any, string) {
	var items []ecs.StrategyItem
	if !decodeStrict(value, &items) || !strings.HasPrefix(strings.TrimSpace(value), "[") {
		return nil, "the text is not a capacity provider strategy"
	}
	seen := map[string]struct{}{}
	attrs := make([]attrValue, 0, len(items))
	for _, item := range items {
		if item.CapacityProvider == nil || strings.TrimSpace(*item.CapacityProvider) == "" {
			return nil, "a strategy item has no capacity provider"
		}
		if item.Weight == nil || item.Base == nil {
			return nil, "a strategy item has no weight or no base"
		}
		if *item.Weight < 0 || *item.Weight > maxStrategyWeight || *item.Base < 0 || *item.Base > maxStrategyBase {
			return nil, "a strategy weight or base is out of range"
		}
		name := *item.CapacityProvider
		if _, ok := seen[name]; ok {
			return nil, "a capacity provider is in the strategy more than once"
		}
		seen[name] = struct{}{}
		attrs = append(attrs, attrValue{name: name, value: objectValue{attrs: []attrValue{
			{name: "base", value: lineValue{text: strconv.Itoa(int(*item.Base))}},
			{name: "weight", value: lineValue{text: strconv.Itoa(int(*item.Weight))}},
		}}})
	}
	slices.SortFunc(attrs, func(a, b attrValue) int {
		return strings.Compare(a.name, b.name)
	})
	return objectOrEmpty(attrs), ""
}

// decodeStrict decodes one JSON value into out.
// It refuses an unknown field, a wrong type, and text after the value.
func decodeStrict(value string, out any) bool {
	dec := json.NewDecoder(bytes.NewReader([]byte(value)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return false
	}
	_, err := dec.Token()
	return err == io.EOF
}

func appendString(attrs []attrValue, name string, value *string) []attrValue {
	if value == nil {
		return attrs
	}
	return append(attrs, attrValue{name: name, value: lineValue{text: quoteHCL(*value)}})
}

func appendBool(attrs []attrValue, name string, value *bool) []attrValue {
	if value == nil {
		return attrs
	}
	return append(attrs, attrValue{name: name, value: lineValue{text: strconv.FormatBool(*value)}})
}

// objectOrEmpty returns {} for an object with no attributes.
func objectOrEmpty(attrs []attrValue) any {
	if len(attrs) == 0 {
		return lineValue{text: "{}"}
	}
	return objectValue{attrs: attrs}
}

// taskRevision matches family:revision.
// A family has letters, numbers, hyphens, and underscores.
var taskRevision = regexp.MustCompile(`^[A-Za-z0-9_-]+:[1-9][0-9]*$`)

// taskDefinitionARN matches a task definition ARN and captures family:revision.
var taskDefinitionARN = regexp.MustCompile(`^arn:[a-z-]+:ecs:[^:/]+:[^:/]+:task-definition/([^/]+)$`)

// convertTaskRevision gives the task definition as family:revision.
// The provider stores this form after an import.
func convertTaskRevision(res inventory.Resource, input catalog.Input) (attrValue, bool, []string, error) {
	value, keys, ok := attributeValue(res, input.From)
	if !ok {
		return attrValue{}, false, nil, nil
	}
	if match := taskDefinitionARN.FindStringSubmatch(value); match != nil {
		value = match[1]
	}
	if !taskRevision.MatchString(value) {
		return attrValue{}, false, nil, convertErr(res, input.To, "the text is not a task definition ARN or family:revision")
	}
	return attrValue{name: input.To, value: lineValue{text: quoteHCL(value)}}, true, keys, nil
}
